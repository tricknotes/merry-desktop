// Projects of several repositories that need each other (F-41).
import { useState } from "preact/hooks";
import { count, list, t } from "../i18n";
import { api, type Bridge, type Project, type Service, type Snapshot } from "./api";
import { HEALTH_LABEL, publicPorts } from "./format";
import { Graph } from "./graph";
import { go } from "./route";
import { Empty, useBusy } from "./ui";

/** The groups of projects that links connect. */
function groups(projects: Project[]): Project[][] {
  const byName = new Map(projects.map((p) => [p.name, p]));
  const seen = new Set<string>();
  const out: Project[][] = [];
  for (const p of [...projects].sort((a, b) => a.name.localeCompare(b.name))) {
    if (seen.has(p.name) || p.needs.length + p.neededBy.length === 0) continue;
    const group: Project[] = [];
    const queue = [p.name];
    while (queue.length > 0) {
      const at = byName.get(queue.pop()!);
      if (!at || seen.has(at.name)) continue;
      seen.add(at.name);
      group.push(at);
      queue.push(...at.needs.map((n) => n.project), ...at.neededBy);
    }
    out.push(group);
  }
  return out;
}

const down = (b: Bridge): boolean => b.health === "stopped" || b.health === "failed" || b.health === "done";

/** What a bridge is called in the picture, where it must not be mixed up with a project. */
const bridgeName = (b: Bridge): string => t(`${b.container}(コンテナ)`, `${b.container} (container)`);

/** A container between projects as one box of the picture. */
function bridgeBox(b: Bridge): Service {
  return { ...box(NO_PROJECT, []), name: bridgeName(b), health: b.health, reason: down(b) ? t("ここを通る通信は届きません", "What goes through it does not arrive") : "" };
}

/** A project as one box of the picture. */
function box(p: Pick<Project, "name" | "health" | "needs">, bridges: Bridge[]): Service {
  return {
    name: p.name,
    health: p.health,
    reason: p.needs
      .filter((n) => n.progress !== "ready")
      .map((n) => t(`依存先の ${n.project}: ${n.reason}`, `Depends on ${n.project}: ${n.reason}`))
      .join("\n"),
    unchecked: false,
    closedPorts: [],
    conflict: null,
    image: "",
    containers: [],
    absent: false,
    dependsOn: [
      ...p.needs.map((n) => ({ service: n.project, condition: n.loop ? "loop" : "service_started", missing: false })),
      ...bridges.filter((b) => b.projects.includes(p.name)).map((b) => ({ service: bridgeName(b), condition: "network", missing: false })),
    ],
    ports: [],
    volumes: [],
    networks: [],
    hostNetwork: false,
    affects: [],
    blockedBy: [],
  };
}

const NO_PROJECT = { name: "", health: "ok" as const, needs: [] };

function subtitle(p: Project): string {
  const made = p.services.filter((s) => !s.absent).length;
  if (made === 0) return t("コンテナなし", "no containers");
  const ports = [...new Set(publicPorts(p.services.flatMap((s) => s.ports)).map((x) => `:${x.public}`))];
  return ports.length > 0 ? ports.join(" ") : t(`${made} サービス`, count(made, "service"));
}

export function WorkspacesPage({ snap }: { snap: Snapshot }) {
  const found = groups(snap.projects);
  const [busy, error, run] = useBusy();
  return (
    <div class="page">
      <header class="top">
        <h1>{t("ワークスペース", "Workspaces")}</h1>
      </header>
      <p class="muted">{t("別々のリポジトリのプロジェクトをつなぐと、1 枚の図で見て、順番に起動できます。つながりはこのアプリが覚え、リポジトリには何も書きません。", "Link projects of different repositories to see them in one picture and start them in order. This app remembers the links; nothing is written to the repositories.")}</p>
      {found.length === 0 && (
        <Empty title={t("つながりがありません", "There are no links")}>
          <p>{t("下で「どのプロジェクトがどれを使うか」を選ぶと、ここに図が出ます。", "Choose below which project uses which, and the picture shows up here.")}</p>
        </Empty>
      )}
      {found.map((g) => (
        <Workspace key={g[0].name} projects={g} bridges={snap.bridges} />
      ))}
      {snap.bridges.length > 0 && <Bridges bridges={snap.bridges} />}
      <Connect snap={snap} busy={busy} connect={(from, to) => run(() => api.linkProjects(from, to))} />
      {error && (
        <p class="error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

function Bridges({ bridges }: { bridges: Bridge[] }) {
  return (
    <section class="workspace">
      <h2>{t("プロジェクトをまたぐコンテナ", "Containers shared between projects")}</h2>
      <p class="muted">
        {t("共有のリバースプロキシなど、いくつものプロジェクトのネットワークにつながっているコンテナです。どのプロジェクトがどれを使うかは分からないので、下で選んでください。", "Containers in the networks of several projects, such as a shared reverse proxy. The app cannot tell which project uses which, so choose below.")}
      </p>
      <ul class="links">
        {bridges.map((b) => (
          <li>
            <span>
              <b>{b.container}</b>
              {t(`(${HEALTH_LABEL[b.health]})は ${list(b.projects)} のネットワークにつながっています`, ` (${HEALTH_LABEL[b.health]}) is in the networks of ${list(b.projects)}`)}
            </span>
            {down(b) && <span class="cause">{t("止まっているので、ここを通る通信は届きません", "It is stopped, so what goes through it does not arrive")}</span>}
          </li>
        ))}
      </ul>
    </section>
  );
}

function Workspace({ projects, bridges }: { projects: Project[]; bridges: Bridge[] }) {
  const [busy, error, run] = useBusy();
  const running = (p: Project) => p.services.some((s) => s.containers.some((c) => ["running", "paused", "restarting"].includes(c.state)));
  const name = projects[0].name;
  const inside = (b: Bridge) => b.projects.filter((x) => projects.some((p) => p.name === x)).length;
  const between = bridges.filter((b) => inside(b) > 1);
  const picture: Project = { ...projects[0], services: [...projects.map((p) => box(p, between)), ...between.map(bridgeBox)] };
  const sub = Object.fromEntries([...projects.map((p) => [p.name, subtitle(p)]), ...between.map((b) => [bridgeName(b), t(`${inside(b)} つをまたぐ`, `shared by ${inside(b)}`)])]);
  const open = (id: string) => {
    const name = id.slice(2);
    if (name) go(between.some((b) => bridgeName(b) === name) ? "#/containers" : `#/project/${encodeURIComponent(name)}`);
  };
  return (
    <section class="workspace">
      <header>
        <h2>{list(projects.map((p) => p.name))}</h2>
        <div class="actions">
          <button type="button" disabled={busy} onClick={() => void run(() => api.startWorkspace(name))}>
            {busy ? t("実行中…", "Working…") : t("順番に起動", "Start in order")}
          </button>
          <button type="button" disabled={busy || !projects.some(running)} onClick={() => void run(() => api.stopWorkspace(name))}>
            {t("すべて停止", "Stop all")}
          </button>
        </div>
      </header>
      {error && (
        <p class="error" role="alert">
          {error}
        </p>
      )}
      <Graph project={picture} volumes={[]} selected="" onSelect={open} sub={sub} />
      <ul class="links">
        {projects.flatMap((p) =>
          p.needs.map((n) => (
            <li>
              <span>
                {t(
                  <>
                    <b>{p.name}</b> は <b>{n.project}</b> を使う
                  </>,
                  <>
                    <b>{p.name}</b> uses <b>{n.project}</b>
                  </>,
                )}
                {n.loop && <small>{t("(互いに使うので、起動の順番には使いません)", " (they use each other, so this does not decide which starts first)")}</small>}
              </span>
              {n.progress !== "ready" && <span class="cause">{n.reason}</span>}
              <button type="button" class="link" disabled={busy} aria-label={t(`${p.name} と ${n.project} のつながりを消す`, `Remove the link between ${p.name} and ${n.project}`)} onClick={() => void run(() => api.unlinkProjects(p.name, n.project))}>
                {t("つながりを消す", "Remove link")}
              </button>
            </li>
          )),
        )}
      </ul>
    </section>
  );
}

function Connect({ snap, busy, connect }: { snap: Snapshot; busy: boolean; connect: (from: string, to: string) => Promise<void> }) {
  const names = snap.projects.map((p) => p.name).sort((a, b) => a.localeCompare(b));
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const linked = (a: string, b: string) => snap.projects.some((p) => p.name === a && (p.needs.some((n) => n.project === b) || p.neededBy.includes(b)));
  // Projects in the same network talk to each other, but it does not say which needs which.
  const pairs = new Map<string, { a: string; b: string; network: string }>();
  for (const n of snap.networks) {
    if (n.builtIn) continue;
    for (const [i, a] of n.projects.entries()) {
      for (const b of n.projects.slice(i + 1)) if (!linked(a, b) && !pairs.has(`${a}\0${b}`)) pairs.set(`${a}\0${b}`, { a, b, network: n.name });
    }
  }
  const shown = [...pairs.values()].slice(0, 8);
  const pick = (value: string, set: (v: string) => void, label: string) => (
    <select aria-label={label} value={value} onChange={(e) => set(e.currentTarget.value)}>
      <option value="">{t("選ぶ", "Choose")}</option>
      {names.map((n) => (
        <option value={n}>{n}</option>
      ))}
    </select>
  );
  return (
    <section class="workspace">
      <h2>{t("プロジェクトをつなぐ", "Link projects")}</h2>
      {shown.length > 0 && (
        <ul class="links">
          {shown.map(({ a, b, network }) => (
            <li>
              <span>
                {t(`${a} と ${b} は同じネットワーク`, `${a} and ${b} are in the same network`)} <code>{network}</code>
                {t(" につながっています", "")}
              </span>
              <button type="button" disabled={busy} onClick={() => void connect(a, b)}>
                {t(`${a} が ${b} を使う`, `${a} uses ${b}`)}
              </button>
              <button type="button" disabled={busy} onClick={() => void connect(b, a)}>
                {t(`${b} が ${a} を使う`, `${b} uses ${a}`)}
              </button>
            </li>
          ))}
        </ul>
      )}
      <form
        class="link-form"
        onSubmit={(e) => {
          e.preventDefault();
          void connect(from, to).then(() => (setFrom(""), setTo("")));
        }}
      >
        {pick(from, setFrom, t("使う側", "The project that uses the other"))} {t("は", "uses")} {pick(to, setTo, t("使われる側", "The project that is used"))} {t("を使う", "")}
        <button type="submit" disabled={busy || !from || !to || from === to}>
          {t("つなぐ", "Link")}
        </button>
      </form>
    </section>
  );
}
