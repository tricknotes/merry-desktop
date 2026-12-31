// One project: the picture, its logs and a table (F-32, F-33).
import { useEffect, useState } from "preact/hooks";
import { api, type Action, type Holder, type Project, type Service, type Snapshot } from "./api";
import { ago, bytes, known, publicPorts, unmet, shortDir, shortImage } from "./format";
import { Graph } from "./graph";
import { Builds } from "./builds";
import { Data } from "./data";
import { Env, useEnv } from "./env";
import { Logs } from "./logs";
import { RemoveProjectDialog } from "./remove";
import { Empty, FolderLine, Ports, Spinner, State, StateMark, useBusy } from "./ui";
import { Shell } from "./shell";
import { growing, lastOf, samplesOf, Sparkline, UsageCharts, useUsage } from "./usage";
import { upCommand } from "./format";
import { go } from "./route";

type Tab = "graph" | "logs" | "table" | "builds" | "data" | "env";
const TABS: [Tab, string][] = [
  ["graph", "図"],
  ["logs", "ログ"],
  ["table", "表"],
  ["builds", "ビルド"],
  ["data", "データ"],
  ["env", "環境変数"],
];

const CONDITION: Record<string, string> = {
  service_started: "起動したら",
  service_healthy: "正常になったら",
  service_completed_successfully: "完了したら",
};

export function ProjectPage({ snap, name, tab }: { snap: Snapshot; name: string; tab: string }) {
  const project = snap.projects.find((p) => p.name === name);
  const [selected, setSelected] = useState("");
  const [removing, setRemoving] = useState(false);
  const [busy, error, run, clear] = useBusy();
  const [shell, setShell] = useState("");
  const [rebuilding, setRebuilding] = useState("");
  const [rebuilt, setRebuilt] = useState(false); // the error is from that
  useEffect(() => {
    setSelected("");
    setShell("");
    clear();
  }, [name]);
  const env = useEnv(name, !!project && project.services.length > 0);
  useUsage(project);
  if (!project) {
    return (
      <Empty title={`${name} はありません`}>
        <p>コンテナもボリュームも残っていません。</p>
        <p>
          <a href="#/">プロジェクトの一覧へ</a>
        </p>
      </Empty>
    );
  }
  const containers = project.services.flatMap((s) => s.containers);
  const active = containers.some((c) => c.state === "running" || c.state === "paused" || c.state === "restarting");
  const act = (action: Action, services: string[] = []) => (setRebuilt(false), run(() => api.actOnProject(name, services, action)));
  const rebuild = async (service: string, freshVolumes: boolean) => {
    setRebuilding(service);
    setRebuilt(true);
    await run(() => api.rebuildService(name, service, freshVolumes));
    setRebuilding("");
  };
  const service = project.services.find((s) => `s:${s.name}` === selected);
  // The history has the rest of it (F-46).
  const buildFailure = rebuilt ? /^.*failed to solve.*$/m.exec(error) : null;
  const missing = env.view?.variables.filter((v) => v.state === "missing" && !v.later).map((v) => v.name) ?? [];
  const current = (TABS.find(([t]) => t === tab)?.[0] ?? "graph") as Tab;

  return (
    <div class="page project">
      <header class="top">
        <div>
          <a class="back" href="#/">
            プロジェクト
          </a>
          <h1>
            {name} <State health={project.health} />
          </h1>
          <FolderLine project={project} />
        </div>
        {containers.length > 0 && (
          <div class="actions">
            <button type="button" disabled={busy} onClick={() => act("start")}>
              起動
            </button>
            <button type="button" disabled={busy || !active} onClick={() => act("stop")}>
              停止
            </button>
            <button type="button" disabled={busy || !active} onClick={() => act("restart")}>
              再起動
            </button>
            <button type="button" disabled={busy} onClick={() => setRemoving(true)}>
              かたづける…
            </button>
          </div>
        )}
      </header>
      {removing && <RemoveProjectDialog name={name} onClose={() => setRemoving(false)} />}
      {rebuilding && <Spinner>{rebuilding} を作り直しています。ビルドの間は、いまのコンテナが動き続けます…</Spinner>}
      {error && !(buildFailure && current === "builds") && (
        <p class="error" role="alert">
          {buildFailure ? buildFailure[0] : error}
          {buildFailure && (
            <>
              {" "}
              <a href={`#/project/${encodeURIComponent(name)}/builds`}>失敗した行と出力を見る</a>
            </>
          )}
        </p>
      )}
      <Needs project={project} active={active} busy={busy} run={run} />
      <Conflicts project={project} busy={busy} run={run} />
      <Problems project={project} onSelect={(s) => (go(`#/project/${encodeURIComponent(name)}`), setSelected(`s:${s}`))} />
      {missing.length > 0 && current !== "env" && containers.length > 0 && (
        <p class="note">
          値のない環境変数があります: {missing.join("、")}{" "}
          <a href={`#/project/${encodeURIComponent(name)}/env`}>値の取り出し方を決める</a>
        </p>
      )}
      {current !== "table" &&
        growing(containers).map((text) => (
          <p class="note">
            {text} <a href={`#/project/${encodeURIComponent(name)}/table`}>推移を見る</a>
          </p>
        ))}
      {containers.length === 0 ? (
        <Empty title="コンテナがありません">
          <p>
            {project.volumes.length > 0
              ? `ボリュームが ${project.volumes.length} 個残っています。使わないものは、かたづけで消せます。`
              : "ネットワークだけが残っています。"}
          </p>
          <p>
            <a class="button" href="#/cleanup">
              かたづけを開く
            </a>
          </p>
        </Empty>
      ) : (
        <>
          <nav class="tabs" aria-label="表示">
            {TABS.map(([t, label]) => (
              <a href={`#/project/${encodeURIComponent(name)}/${t}`} aria-current={t === current ? "page" : undefined}>
                {label}
              </a>
            ))}
          </nav>
          {current === "graph" && (
            <div class="split">
              <Graph project={project} volumes={snap.volumes} selected={selected} onSelect={setSelected} />
              {service && !service.absent && <ServicePanel project={project} service={service} snap={snap} busy={busy} act={act} rebuild={rebuild} openShell={setShell} onSelect={(s) => setSelected(`s:${s}`)} onClose={() => setSelected("")} />}
              {service?.absent && <AbsentPanel project={project} service={service} onSelect={(s) => setSelected(`s:${s}`)} onClose={() => setSelected("")} />}
              {selected.startsWith("v:") && <VolumePanel snap={snap} name={selected.slice(2)} onClose={() => setSelected("")} />}
            </div>
          )}
          {current === "logs" && <Logs containers={containers} />}
          {current === "table" && <Table project={project} />}
          {current === "builds" && <Builds project={project} />}
          {current === "data" && <Data project={project} />}
          {current === "env" && <Env project={project} env={env} />}
          {shell && (
            <Shell key={shell} title={shell} containers={project.services.find((s) => s.name === shell)?.containers ?? []} onClose={() => setShell("")} />
          )}
        </>
      )}
    </div>
  );
}

/** The projects of other repositories this one needs (F-41). */
function Needs({ project, active, busy, run }: { project: Project; active: boolean; busy: boolean; run: (f: () => Promise<unknown>) => Promise<void> }) {
  if (project.needs.length + project.neededBy.length === 0) return null;
  const link = (name: string) => <a href={`#/project/${encodeURIComponent(name)}`}>{name}</a>;
  const list = (names: string[]) => names.map((n, i) => [i > 0 && "、", link(n)]);
  const down = unmet(project);
  return (
    <section class={down.length > 0 ? "note needs" : "needs"} aria-label="つながっているプロジェクト">
      {down.map((n) => (
        <span>
          <b>依存先の {link(n.project)}</b> {n.reason}
        </span>
      ))}
      {down.length > 0 && (
        <button type="button" disabled={busy} onClick={() => void run(() => api.startWithNeeds(project.name))}>
          {busy ? "実行中…" : active ? "依存先を起動" : "依存先から順に起動"}
        </button>
      )}
      {down.length === 0 && project.needs.length > 0 && <span>使っているプロジェクト: {list(project.needs.map((n) => n.project))}</span>}
      {project.neededBy.length > 0 && <span>このプロジェクトを使うもの: {list(project.neededBy)}</span>}
      <a href="#/workspaces">つながりを見る</a>
    </section>
  );
}

/** Who has the ports and names this project needs, and the way out (F-40). */
function Conflicts({ project, busy, run }: { project: Project; busy: boolean; run: (f: () => Promise<unknown>) => Promise<void> }) {
  const found = project.services.filter((s) => s.conflict && (s.health === "failed" || s.absent));
  // One button frees everything: a second one would find the next conflict.
  const holders = new Map(found.flatMap((s) => (s.conflict?.port && s.conflict.holder ? [[s.conflict.holder.id, s.conflict.holder] as const] : [])));
  const label = (h: Holder) => (h.project ? `${h.project} の ${h.service}` : h.name);
  const names = [...new Set([...holders.values()].map(label))];
  const free = async () => {
    for (const id of holders.keys()) await api.actOnContainer(id, "stop");
    await api.actOnProject(project.name, [], "start");
  };
  if (found.length === 0) return null;
  return (
    <section class="note conflicts" aria-label="ぶつかっているもの">
      <ul>
        {found.map((s) => (
          <li>
            <b>{s.name}</b> {s.reason}
            {s.conflict?.holder?.project && (
              <>
                {" "}
                <a href={`#/project/${encodeURIComponent(s.conflict.holder.project)}`}>{s.conflict.holder.project} を開く</a>
              </>
            )}
            {s.conflict?.name && <small>名前を空けるには、そのコンテナを削除するか、Compose ファイルの container_name を変えます。</small>}
          </li>
        ))}
      </ul>
      {holders.size > 0 && (
        <button type="button" disabled={busy} onClick={() => void run(free)}>
          {busy ? "実行中…" : `${names.join("、")} を止めて、${project.name} を起動`}
        </button>
      )}
    </section>
  );
}

/** What is broken, why, and what it takes down with it. */
function Problems({ project, onSelect }: { project: Project; onSelect: (service: string) => void }) {
  const failed = project.services.filter((s) => (s.health === "failed" || s.closedPorts.length > 0) && !s.conflict);
  if (failed.length === 0) return null;
  // A cause first: services that fail because of another one come after it.
  failed.sort((a, b) => a.blockedBy.length - b.blockedBy.length);
  return (
    <section class="problems" aria-label="問題">
      {failed.map((s) => {
        const output = s.containers.find((c) => c.output)?.output;
        return (
          <button type="button" onClick={() => onSelect(s.name)}>
            <StateMark health={s.health} />
            <span>
              <b>{s.name}</b> {s.reason}
              {output && <code>{output.split("\n").at(-1)}</code>}
              {s.affects.length > 0 && <small>影響: {s.affects.join("、")}</small>}
            </span>
          </button>
        );
      })}
    </section>
  );
}

function ServicePanel(props: {
  project: Project;
  service: Service;
  snap: Snapshot;
  busy: boolean;
  act: (a: Action, services: string[]) => void;
  rebuild: (service: string, freshVolumes: boolean) => Promise<void>;
  openShell: (service: string) => void;
  onSelect: (service: string) => void;
  onClose: () => void;
}) {
  const { service: s, snap, busy, act } = props;
  const active = s.containers.some((c) => c.state === "running" || c.state === "paused" || c.state === "restarting");
  const output = s.containers.find((c) => c.output)?.output;
  const stateOf = (name: string) => props.project.services.find((x) => x.name === name)?.health ?? "stopped";
  const [showLogs, setShowLogs] = useState(false);
  const [freshVolumes, setFreshVolumes] = useState(false);
  const anonymous = s.volumes.filter((m) => snap.volumes.find((v) => v.name === m.name)?.anonymous);
  useEffect(() => {
    setShowLogs(s.health === "failed");
    setFreshVolumes(false);
  }, [s.name]);
  return (
    <aside class="panel" aria-label={s.name}>
      <header>
        <h2>{s.name}</h2>
        <button type="button" class="close" aria-label="閉じる" onClick={props.onClose}>
          ×
        </button>
      </header>
      <p>
        <State health={s.health} unchecked={s.unchecked} /> {s.reason}
      </p>
      {s.closedPorts.length > 0 && (
        <p>
          <button type="button" class="link" disabled={busy} title="ポートを使わなくなったサービスのとき" onClick={() => void api.forgetPorts(props.project.name, s.name)}>
            これでよい(ポートを待たない)
          </button>
        </p>
      )}
      {output && <pre>{output}</pre>}
      {s.blockedBy.length > 0 && (
        <p class="note">
          依存先に問題があります:{" "}
          {s.blockedBy.map((b) => (
            <button type="button" class="link" onClick={() => props.onSelect(b)}>
              {b}
            </button>
          ))}
        </p>
      )}
      <div class="actions">
        <button type="button" disabled={busy || active} onClick={() => act("start", [s.name])}>
          起動
        </button>
        <button type="button" disabled={busy || !active} onClick={() => act("stop", [s.name])}>
          停止
        </button>
        <button type="button" disabled={busy || !active} onClick={() => act("restart", [s.name])}>
          再起動
        </button>
        <button
          type="button"
          disabled={busy}
          title="イメージをビルドし直し(ビルドの設定があるとき)、このサービスのコンテナだけを入れ替えます。環境変数と Compose ファイルの変更も反映します"
          onClick={() => void props.rebuild(s.name, freshVolumes)}
        >
          作り直す
        </button>
        <button type="button" disabled={!s.containers.some((c) => c.state === "running")} onClick={() => props.openShell(s.name)}>
          シェル
        </button>
        <button type="button" aria-pressed={showLogs} onClick={() => setShowLogs(!showLogs)}>
          ログ
        </button>
      </div>
      {anonymous.length > 0 && (
        <label class="choice">
          <input type="checkbox" checked={freshVolumes} disabled={busy} onChange={(e) => setFreshVolumes(e.currentTarget.checked)} />
          <span>
            作り直すとき、{anonymous.map((m) => m.target).join("、")} も新しくする
            <small>匿名ボリュームです。いまの中身は引き継がず、古いものは「かたづけ」に出ます</small>
          </span>
        </label>
      )}
      {showLogs && <Logs containers={s.containers} />}
      <dl>
        <dt>イメージ</dt>
        <dd>
          <code>{shortImage(s.image)}</code>
        </dd>
        {publicPorts(s.ports).length > 0 && (
          <>
            <dt>公開ポート</dt>
            <dd>
              <Ports ports={s.ports} />
            </dd>
          </>
        )}
        {s.hostNetwork && (
          <>
            <dt>ネットワーク</dt>
            <dd>ホストのネットワークをそのまま使います(公開ポートは表示できません)</dd>
          </>
        )}
        {s.dependsOn.length > 0 && (
          <>
            <dt>依存先</dt>
            <dd>
              <ul>
                {s.dependsOn.map((d) => (
                  <li>
                    <StateMark health={stateOf(d.service)} />{" "}
                    <button type="button" class="link" onClick={() => props.onSelect(d.service)}>
                      {d.service}
                    </button>{" "}
                    <small>{d.missing ? "まだ作られていません" : `${CONDITION[d.condition] ?? d.condition}起動`}</small>
                  </li>
                ))}
              </ul>
            </dd>
          </>
        )}
        {s.affects.length > 0 && (
          <>
            <dt>これに依存するもの</dt>
            <dd>{s.affects.join("、")}</dd>
          </>
        )}
        {s.volumes.length > 0 && (
          <>
            <dt>データとファイル</dt>
            <dd>
              <ul>
                {s.volumes.map((m) => {
                  const v = snap.volumes.find((x) => x.name === m.name);
                  return (
                    <li>
                      <code>{m.target}</code>{" "}
                      <small title={m.source}>
                        ← {m.type === "volume" ? (v?.anonymous ? "匿名ボリューム" : `ボリューム ${v?.short ?? m.name}`) : m.type === "bind" ? shortDir(m.source) : m.type}
                        {m.readOnly && "(読み取り専用)"}
                      </small>
                    </li>
                  );
                })}
              </ul>
            </dd>
          </>
        )}
        <dt>コンテナ</dt>
        <dd>
          <ul>
            {s.containers.map((c) => (
              <li>
                <StateMark health={c.health} /> {c.name}
                {c.oneOff && <span class="tag">run</span>}
                <br />
                <small>
                  {c.status}
                  {c.restarts > 0 && `、再起動 ${c.restarts} 回`}
                </small>
              </li>
            ))}
          </ul>
        </dd>
      </dl>
    </aside>
  );
}

/** A service of the Compose file that was not started (or whose container was removed). */
function AbsentPanel({ project, service: s, onSelect, onClose }: { project: Project; service: Service; onSelect: (service: string) => void; onClose: () => void }) {
  const command = upCommand(project, s.name);
  const [copied, setCopied] = useState(false);
  useEffect(() => setCopied(false), [command]);
  return (
    <aside class="panel" aria-label={s.name}>
      <header>
        <h2>{s.name}</h2>
        <button type="button" class="close" aria-label="閉じる" onClick={onClose}>
          ×
        </button>
      </header>
      {s.conflict && <p class="note">{s.reason}</p>}
      <p>Compose ファイルにありますが、コンテナはまだ作られていません。作るには、ターミナルで次を実行します。</p>
      <pre class="command">{command}</pre>
      <div class="actions">
        <button type="button" onClick={() => void navigator.clipboard.writeText(command).then(() => setCopied(true), () => {})}>
          {copied ? "コピーしました" : "コピー"}
        </button>
      </div>
      <dl>
        {s.image && (
          <>
            <dt>イメージ</dt>
            <dd>
              <code>{shortImage(s.image)}</code>
            </dd>
          </>
        )}
        {s.dependsOn.length > 0 && (
          <>
            <dt>依存先</dt>
            <dd>
              <ul>
                {s.dependsOn.map((d) => (
                  <li>
                    <button type="button" class="link" onClick={() => onSelect(d.service)}>
                      {d.service}
                    </button>{" "}
                    <small>{d.missing ? "まだ作られていません" : `${CONDITION[d.condition] ?? d.condition}起動`}</small>
                  </li>
                ))}
              </ul>
            </dd>
          </>
        )}
      </dl>
    </aside>
  );
}

function VolumePanel({ snap, name, onClose }: { snap: Snapshot; name: string; onClose: () => void }) {
  const v = snap.volumes.find((x) => x.name === name);
  return (
    <aside class="panel" aria-label={name}>
      <header>
        <h2>{v?.anonymous ? "匿名ボリューム" : (v?.short ?? name)}</h2>
        <button type="button" class="close" aria-label="閉じる" onClick={onClose}>
          ×
        </button>
      </header>
      <dl>
        <dt>名前</dt>
        <dd>
          <code>{name}</code>
        </dd>
        <dt>使っているコンテナ</dt>
        <dd>
          <ul>{v?.usedBy.map((c) => <li>{c}</li>)}</ul>
        </dd>
        {v && known(v.created) && (
          <>
            <dt>作成</dt>
            <dd>{ago(v.created)}</dd>
          </>
        )}
      </dl>
    </aside>
  );
}

function Table({ project }: { project: Project }) {
  const containers = project.services.flatMap((s) => s.containers);
  const running = containers.filter((c) => c.state === "running");
  const usage = new Map(running.flatMap((c) => [[c.id, lastOf(c)] as const]));
  const values = [...usage.values()].filter((u) => u !== undefined);
  const total = values.reduce((a, u) => ({ cpu: a.cpu + u.cpu, mem: a.mem + u.memory }), { cpu: 0, mem: 0 });
  const [picked, setPicked] = useState("");
  // The one that uses most memory first, chosen once it is known.
  useEffect(() => {
    if (picked || values.length === 0) return;
    const of = (s: Service) => s.containers.reduce((n, c) => n + (usage.get(c.id)?.memory ?? 0), 0);
    setPicked([...project.services].sort((a, b) => of(b) - of(a))[0].name);
  });
  const shown = project.services.find((s) => s.name === picked);
  return (
    <>
      <div class="scroll">
        <table class="list">
          <thead>
            <tr>
              <th>サービス</th>
              <th>状態</th>
              <th>イメージ</th>
              <th>ポート</th>
              <th class="num">CPU</th>
              <th class="num">メモリ</th>
            </tr>
          </thead>
          <tbody>
            {project.services.flatMap((s) =>
              s.containers.map((c, i) => (
                <tr class={s.name === picked ? "picked" : undefined}>
                  <td>
                    {i === 0 && (
                      <button type="button" class="link" aria-pressed={s.name === picked} title="推移を見る" onClick={() => setPicked(s.name)}>
                        <b>{s.name}</b>
                      </button>
                    )}
                    {s.containers.length > 1 && <small> {c.name}</small>}
                  </td>
                  <td>
                    <StateMark health={s.containers.length > 1 ? c.health : s.health} /> <small>{c.reason || c.status}</small>
                  </td>
                  <td>
                    <code>{shortImage(c.image)}</code>
                  </td>
                  <td>
                    <Ports ports={c.ports} />
                  </td>
                  <td class="num">
                    <Sparkline samples={samplesOf(c)} of="cpu" /> <span class="value">{usage.get(c.id) && `${usage.get(c.id)!.cpu.toFixed(1)}%`}</span>
                  </td>
                  <td class="num">
                    <Sparkline samples={samplesOf(c)} of="memory" /> <span class="value">{usage.get(c.id) && bytes(usage.get(c.id)!.memory)}</span>
                  </td>
                </tr>
              )),
            )}
          </tbody>
          {running.length > 1 && total.mem > 0 && (
            <tfoot>
              <tr>
                <td colSpan={4}>合計(CPU は 100% が 1 コア分)</td>
                <td class="num">{total.cpu.toFixed(1)}%</td>
                <td class="num">{bytes(total.mem)}</td>
              </tr>
            </tfoot>
          )}
        </table>
      </div>
      {shown && <UsageCharts name={shown.name} containers={shown.containers.filter((c) => samplesOf(c).length > 0 || c.state === "running")} />}
    </>
  );
}
