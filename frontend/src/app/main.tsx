import { render } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { t } from "../i18n";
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
    ["projects", t("プロジェクト", "Projects"), snap?.projects.filter((p) => p.services.length > 0).length],
    ["workspaces", t("ワークスペース", "Workspaces")],
    ["cleanup", t("かたづけ", "Clean up")],
    ["containers", t("コンテナ", "Containers"), snap ? snap.loose.length + snap.projects.reduce((n, p) => n + p.services.reduce((m, s) => m + s.containers.length, 0), 0) : undefined],
    ["volumes", t("ボリューム", "Volumes"), snap?.volumes.length],
    ["images", t("イメージ", "Images"), snap?.images.length],
    ["networks", t("ネットワーク", "Networks"), snap?.networks.length],
  ];
  const at = page === "project" ? "projects" : page;
  return (
    <>
      <nav class="side" aria-label={t("メニュー", "Menu")}>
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
        {app?.vm && <a href="/settings.html">{t("VM の設定", "VM settings")}</a>}
        <LanguagePicker />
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
            <button type="button" class="close" aria-label={t("閉じる", "Close")} onClick={() => setNotices(notices.filter((x) => x !== n))}>
              ×
            </button>
          </p>
        ))}
        {!snap ? (
          error ? (
            <NoEngine error={error} app={app} onRetry={reload} />
          ) : (
            <Spinner>{t("読み込んでいます", "Loading")}</Spinner>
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
          <Empty title={t("ページがありません", "There is no such page")}>
            <a href="#/">{t("プロジェクトの一覧へ", "Go to the projects")}</a>
          </Empty>
        )}
      </main>
    </>
  );
}

/** Changes the language of the whole app; the page then loads again (F-47). */
function LanguagePicker() {
  const [chosen, setChosen] = useState<string | null>(null);
  useEffect(() => {
    api.language().then((l) => setChosen(l.chosen), () => {});
  }, []);
  if (chosen === null) return null;
  return (
    <select class="language" aria-label="言語 / Language" value={chosen} onChange={(e) => void api.setLanguage(e.currentTarget.value).catch(() => {})}>
      <option value="">{t("言語: PC の設定", "Language: auto")}</option>
      <option value="ja">日本語</option>
      <option value="en">English</option>
    </select>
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
          <b>{engine?.connected ? engine.endpoint.name : engine ? t("未接続", "Not connected") : t("接続中…", "Connecting…")}</b>
          {engine?.connected && (
            <small>
              {[engine.version, `${engine.cpus} CPU`, bytes(engine.memory)].join(t("・", " · "))}
            </small>
          )}
        </span>
      </button>
      {open && (
        <ul role="menu">
          <li>
            <button type="button" role="menuitemradio" aria-checked={engine?.preferred === ""} onClick={() => pick("")}>
              {t("自動で選ぶ", "Choose automatically")}
            </button>
          </li>
          {!list && <li class="muted">{t("探しています…", "Looking…")}</li>}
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
    <Empty title={t("Docker Engine に接続できません", "Cannot connect to a Docker Engine")}>
      <p>{t("Docker Desktop、Colima、Rancher Desktop、Docker Engine のいずれかを起動すると、自動でつながります。", "Start Docker Desktop, Colima, Rancher Desktop or Docker Engine, and the app connects by itself.")}</p>
      {app?.os === "darwin" && (
        <p>
          {t(
            <>
              まだ入れていない場合は、<code>brew install colima docker docker-compose</code> のあと <code>colima start</code> で使えます。
            </>,
            <>
              If you have none of them yet, run <code>brew install colima docker docker-compose</code> and then <code>colima start</code>.
            </>,
          )}
        </p>
      )}
      {app?.vm && (
        <p>
          {!vm ? null : !vm.setUp ? (
            <>
              {t("Docker Engine がない場合は、このアプリが WSL2 の VM を用意します。", "Without a Docker Engine, this app can set up a WSL2 VM.")}{" "}
              <a href="/setup.html">{t("セットアップを始める", "Start the setup")}</a>
            </>
          ) : vm.sleeping ? (
            <button type="button" class="primary" disabled={busy} onClick={vmAction(api.wakeVM)}>
              {t("休止中のエンジンを再開", "Wake the sleeping engine")}
            </button>
          ) : (
            <button type="button" class="primary" disabled={busy || vm.status === "starting"} onClick={vmAction(api.startVM)}>
              {busy || vm.status === "starting" ? t("起動しています…", "Starting…") : t("このアプリの VM を起動", "Start the VM of this app")}
            </button>
          )}
        </p>
      )}
      <p>
        <button type="button" onClick={() => void onRetry()}>
          {t("もう一度つなぐ", "Try again")}
        </button>
      </p>
      {vmError && <p class="error">{vmError}</p>}
      <details>
        <summary>{t("くわしい理由", "Details")}</summary>
        <pre>{rest.length > 0 ? rest.join("\n") : first}</pre>
      </details>
    </Empty>
  );
}

render(<Main />, document.getElementById("app")!);
