// All projects on one page (F-31).
import { useState } from "preact/hooks";
import { count, list, paren, t } from "../i18n";
import { api, type Action, type Project, type Snapshot } from "./api";
import { ago, HEALTH_LABEL, known } from "./format";
import { unmet } from "./format";
import { Empty, FolderLine, Ports, State, StateMark, useBusy } from "./ui";
import { go } from "./route";

const isActive = (p: Project): boolean =>
  p.services.some((s) => s.containers.some((c) => c.state === "running" || c.state === "paused" || c.state === "restarting"));

export function ProjectsPage({ snap }: { snap: Snapshot }) {
  const [text, setText] = useState("");
  const needle = text.toLowerCase();
  const match = (p: Project): boolean =>
    [p.name, p.dir, p.folder.branch, ...p.services.map((s) => s.name)].some((s) => s.toLowerCase().includes(needle));
  const withContainers = snap.projects.filter((p) => p.services.length > 0);
  const leftovers = snap.projects.filter((p) => p.services.length === 0 && p.volumes.length + p.networks.length > 0);
  const some = list(leftovers.slice(0, 4).map((p) => p.name));
  const shown = withContainers.filter(match);

  // Worktrees of one repository are shown together.
  const groups = new Map<string, Project[]>();
  const failed = shown.filter((p) => p.health === "failed");
  for (const p of shown.filter((p) => p.health !== "failed")) {
    const key = p.folder.repo || `\0${p.name}`;
    groups.set(key, [...(groups.get(key) ?? []), p]);
  }
  const single = [...groups.values()].filter((g) => g.length === 1).flat();
  const several = [...groups.entries()].filter(([, g]) => g.length > 1);

  return (
    <div class="page">
      <header class="top">
        <h1>{t("プロジェクト", "Projects")}</h1>
        {withContainers.length > 0 && (
          <input type="search" placeholder={t("名前・フォルダ・ブランチで探す", "Search names, folders, branches")} aria-label={t("プロジェクトを探す", "Search projects")} value={text} onInput={(e) => setText(e.currentTarget.value)} />
        )}
      </header>
      {withContainers.length === 0 && (
        <Empty title={t("Compose プロジェクトがありません", "There are no Compose projects")}>
          <p>
            {t(<>compose.yml のあるフォルダで <code>docker compose up -d</code> を実行すると、ここに表示されます。</>, <>Run <code>docker compose up -d</code> in a folder with a compose.yml, and it shows up here.</>)}
          </p>
        </Empty>
      )}
      {withContainers.length > 0 && shown.length === 0 && <Empty title={t("一致するプロジェクトがありません", "No project matches")} />}
      {failed.length > 0 && (
        <section class="repo">
          <h2>{t("確認が必要", "Needs attention")}</h2>
          <div class="cards">
            {failed.map((p) => (
              <Card key={p.name} project={p} />
            ))}
          </div>
        </section>
      )}
      {several.map(([repo, ps]) => (
        <section class="repo">
          <h2>
            {repo.split(/[/\\]/).at(-1)} <small>{t(`${ps.length} プロジェクト`, count(ps.length, "project"))}</small>
          </h2>
          <div class="cards">
            {ps.map((p) => (
              <Card key={p.name} project={p} />
            ))}
          </div>
        </section>
      ))}
      {several.length + failed.length > 0 && single.length > 0 && <h2 class="rest">{t("そのほか", "Others")}</h2>}
      <div class="cards">
        {single.map((p) => (
          <Card key={p.name} project={p} />
        ))}
      </div>
      {leftovers.length > 0 && !needle && (
        <p class="note">
          {t(
            `コンテナのないプロジェクトが ${leftovers.length} 件あり、ボリュームかネットワークだけが残っています(${some}${leftovers.length > 4 ? " など" : ""})。`,
            `Only volumes or networks are left of ${count(leftovers.length, "project")} (${some}${leftovers.length > 4 ? " and others" : ""}).`,
          )}{" "}
          <a href="#/cleanup">{t("かたづけで確かめる", "Check under Clean up")}</a>
        </p>
      )}
    </div>
  );
}

function Card({ project: p }: { project: Project }) {
  const [busy, error, run] = useBusy();
  const active = isActive(p);
  const act = (a: Action) => run(() => api.actOnProject(p.name, [], a));
  const url = `#/project/${encodeURIComponent(p.name)}`;
  const failed = p.services.filter((s) => s.health === "failed");
  const made = p.services.filter((s) => !s.absent);
  return (
    <article class={`card ${p.health}`} onClick={() => go(url)}>
      <h3>
        <a href={url} onClick={(e) => e.stopPropagation()}>
          {p.name}
        </a>
        <State health={p.health} />
      </h3>
      <FolderLine project={p} />
      <div class="dots" aria-label={t(`${made.length} サービス`, count(made.length, "service"))}>
        {made.map((s) => (
          <span title={`${s.name}: ${HEALTH_LABEL[s.health]}${s.reason ? paren(s.reason) : ""}`}>
            <StateMark health={s.health} size={14} />
          </span>
        ))}
        <small>
          {t(`${made.length} サービス`, count(made.length, "service"))}
          {made.length < p.services.length && t(`(ほかに未作成 ${p.services.length - made.length})`, ` (+ ${p.services.length - made.length} not created)`)}
        </small>
      </div>
      {failed.length > 0 && (
        <p class="cause">
          {failed[0].name}: {failed[0].reason}
          {failed.length > 1 && t(` ほか ${failed.length - 1} 件`, ` and ${failed.length - 1} more`)}
        </p>
      )}
      {active && unmet(p).map((n) => (
        <p>
          {t("依存先の", "Depends on")} {n.project}: {n.reason}
        </p>
      ))}
      {error && <p class="error">{error}</p>}
      <footer>
        <span class="ports">
          <Ports ports={p.services.flatMap((s) => s.ports)} />
          {!active && known(p.lastUsed) && <small>{t("最後の使用", "Last used")}: {ago(p.lastUsed)}</small>}
        </span>
        <button
          type="button"
          disabled={busy}
          onClick={(e) => {
            e.stopPropagation();
            void act(active ? "stop" : "start");
          }}
        >
          {busy ? t("実行中…", "Working…") : active ? t("停止", "Stop") : t("起動", "Start")}
        </button>
      </footer>
    </article>
  );
}
