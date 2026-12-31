import { render } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { on } from "../native";
import { api, type App, type Endpoint, type Engine, type Snapshot } from "./api";
import { CleanupPage } from "./cleanup";
import { bytes } from "./format";
import { ContainersPage, ImagesPage, NetworksPage, VolumesPage } from "./lists";
import { ProjectPage } from "./project";
import { ProjectsPage } from "./projects";
import { useRoute } from "./route";
import { Empty, message, Spinner, useBusy } from "./ui";
import { WorkspacesPage } from "./workspaces";
import "./app.css";

// Events trigger updates; this catches what happens while there are none
// (such as an engine that stops answering).
const REFRESH = 15000;

function useBoard(): { engine: Engine | null; snap: Snapshot | null; error: string; reload: () => Promise<void>; reset: () => void } {
  const [engine, setEngine] = useState<Engine | null>(null);
  const [snap, setSnap] = useState<Snapshot | null>(null);
  const [error, setError] = useState("");
  const running = useRef(false);
  const again = useRef(false);
  const load = async (): Promise<void> => {
    if (running.current) {
      again.current = true;
      return;
    }
    running.current = true;
    do {
      again.current = false;
      try {
        const e = await api.engine();
        setEngine(e);
        if (e.connected) setSnap(await api.overview());
        else setSnap(null);
        setError(e.error);
      } catch (e) {
        setError(message(e));
      }
    } while (again.current);
    running.current = false;
  };
  useEffect(() => {
    void load();
    on("board:changed", () => void load());
    const t = setInterval(() => void load(), REFRESH);
    return () => clearInterval(t);
  }, []);
  return { engine, snap, error, reload: load, reset: () => setSnap(null) };
}

function Main() {
  const route = useRoute();
  const [app, setApp] = useState<App | null>(null);
  const { engine, snap, error, reload, reset } = useBoard();
  const [notices, setNotices] = useState<string[]>([]);
  useEffect(() => {
    api.app().then(setApp, () => {});
    on("vm:notice", (n) => setNotices((all) => [...all.slice(-2), String(n)]));
  }, []);
  useEffect(() => document.querySelector("main")?.scrollTo(0, 0), [route[0], route[1]]);

  const page = route[0] || "projects";
  const failed = snap?.projects.filter((p) => p.health === "failed").length ?? 0;
  const links: [string, string, number?][] = [
    ["projects", "プロジェクト", snap?.projects.filter((p) => p.services.length > 0).length],
    ["workspaces", "ワークスペース"],
    ["cleanup", "かたづけ"],
    ["containers", "コンテナ", snap ? snap.loose.length + snap.projects.reduce((n, p) => n + p.services.reduce((m, s) => m + s.containers.length, 0), 0) : undefined],
    ["volumes", "ボリューム", snap?.volumes.length],
    ["images", "イメージ", snap?.images.length],
    ["networks", "ネットワーク", snap?.networks.length],
  ];
  const at = page === "project" ? "projects" : page;
  return (
    <>
      <nav class="side" aria-label="メニュー">
        <EnginePicker
          engine={engine}
          onPick={async (id) => {
            reset();
            await api.selectEndpoint(id).catch(() => {});
            await reload();
          }}
        />
        {links.map(([id, label, n]) => (
          <a href={`#/${id}`} aria-current={at === id ? "page" : undefined}>
            {label}
            {id === "projects" && failed > 0 ? <span class="badge">{failed}</span> : n !== undefined && <small>{n}</small>}
          </a>
        ))}
        <span class="grow" />
        {app?.vm && <a href="/settings.html">VM の設定</a>}
        {app && (
          <small class="version">
            {app.name} {app.version}
          </small>
        )}
      </nav>
      <main>
        {notices.map((n) => (
          <p class="note notice">
            {n}
            <button type="button" class="close" aria-label="閉じる" onClick={() => setNotices(notices.filter((x) => x !== n))}>
              ×
            </button>
          </p>
        ))}
        {!snap ? (
          error ? (
            <NoEngine error={error} app={app} onRetry={reload} />
          ) : (
            <Spinner>読み込んでいます</Spinner>
          )
        ) : page === "projects" ? (
          <ProjectsPage snap={snap} />
        ) : page === "project" ? (
          <ProjectPage snap={snap} name={route[1] ?? ""} tab={route[2] ?? ""} />
        ) : page === "workspaces" ? (
          <WorkspacesPage snap={snap} />
        ) : page === "cleanup" ? (
          <CleanupPage engine={engine?.endpoint.id ?? ""} />
        ) : page === "containers" ? (
          <ContainersPage snap={snap} />
        ) : page === "volumes" ? (
          <VolumesPage snap={snap} />
        ) : page === "images" ? (
          <ImagesPage snap={snap} />
        ) : page === "networks" ? (
          <NetworksPage snap={snap} />
        ) : (
          <Empty title="ページがありません">
            <a href="#/">プロジェクトの一覧へ</a>
          </Empty>
        )}
      </main>
    </>
  );
}

function EnginePicker({ engine, onPick }: { engine: Engine | null; onPick: (id: string) => Promise<void> }) {
  const [list, setList] = useState<Endpoint[] | null>(null);
  const [open, setOpen] = useState(false);
  const show = () => {
    setOpen(!open);
    if (!open) {
      setList(null);
      api.endpoints().then(setList, () => setList([]));
    }
  };
  const pick = (id: string) => {
    setOpen(false);
    void onPick(id);
  };
  return (
    <div class="engine">
      <button type="button" aria-expanded={open} onClick={show} title={engine?.connected ? engine.endpoint.address : engine?.error}>
        <i class={engine?.connected ? "on" : engine ? "off" : ""} />
        <span>
          <b>{engine?.connected ? engine.endpoint.name : engine ? "未接続" : "接続中…"}</b>
          {engine?.connected && (
            <small>
              {engine.version}・{engine.cpus} CPU・{bytes(engine.memory)}
            </small>
          )}
        </span>
      </button>
      {open && (
        <ul role="menu">
          <li>
            <button type="button" role="menuitemradio" aria-checked={engine?.preferred === ""} onClick={() => pick("")}>
              自動で選ぶ
            </button>
          </li>
          {!list && <li class="muted">探しています…</li>}
          {list?.map((e) => (
            <li>
              <button type="button" role="menuitemradio" aria-checked={engine?.preferred === e.id} onClick={() => pick(e.id)}>
                {e.name}
                <small>{e.address}</small>
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function NoEngine({ error, app, onRetry }: { error: string; app: App | null; onRetry: () => Promise<void> }) {
  const [first, ...rest] = error.split("\n");
  const [vm, setVM] = useState<{ setUp: boolean; status: string; sleeping: boolean } | null>(null);
  const [busy, vmError, run] = useBusy();
  useEffect(() => {
    if (app?.vm) api.ownVM().then(setVM, () => {});
  }, [app?.vm, error]);
  const vmAction = (f: () => Promise<void>) => () =>
    void run(async () => {
      await f();
      await onRetry();
    });
  return (
    <Empty title="Docker Engine に接続できません">
      <p>Docker Desktop、Colima、Rancher Desktop、Docker Engine のいずれかを起動すると、自動でつながります。</p>
      {app?.os === "darwin" && (
        <p>
          まだ入れていない場合は、<code>brew install colima docker docker-compose</code> のあと <code>colima start</code> で使えます。
        </p>
      )}
      {app?.vm && (
        <p>
          {!vm ? null : !vm.setUp ? (
            <>
              Docker Engine がない場合は、このアプリが WSL2 の VM を用意します。 <a href="/setup.html">セットアップを始める</a>
            </>
          ) : vm.sleeping ? (
            <button type="button" class="primary" disabled={busy} onClick={vmAction(api.wakeVM)}>
              休止中のエンジンを再開
            </button>
          ) : (
            <button type="button" class="primary" disabled={busy || vm.status === "starting"} onClick={vmAction(api.startVM)}>
              {busy || vm.status === "starting" ? "起動しています…" : "このアプリの VM を起動"}
            </button>
          )}
        </p>
      )}
      <p>
        <button type="button" onClick={() => void onRetry()}>
          もう一度つなぐ
        </button>
      </p>
      {vmError && <p class="error">{vmError}</p>}
      <details>
        <summary>くわしい理由</summary>
        <pre>{rest.length > 0 ? rest.join("\n") : first}</pre>
      </details>
    </Empty>
  );
}

render(<Main />, document.getElementById("app")!);
