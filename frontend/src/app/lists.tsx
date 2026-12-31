// Plain lists of everything in the engine (F-36).
import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import { count, list, t } from "../i18n";
import { api, type Action, type Container, type Item, type Snapshot } from "./api";
import { ago, bytes, known, shortImage } from "./format";
import { Logs } from "./logs";
import { RemoveDialog, type Picked } from "./remove";
import { Shell } from "./shell";
import { Check, Empty, Ports, StateMark, useBusy } from "./ui";

interface Row {
  item: Item;
  /** Why it cannot be removed; empty if it can. */
  used: string;
  cells: ComponentChildren[];
  search: string;
}

const ProjectLink = ({ name }: { name: string }) =>
  name ? <a href={`#/project/${encodeURIComponent(name)}`}>{name}</a> : <span class="muted">—</span>;

const users = (names: string[]) =>
  names.length === 0 ? <span class="muted">{t("なし", "none")}</span> : <span title={names.join("\n")}>{list(names.slice(0, 2))}{names.length > 2 && t(` ほか ${names.length - 2}`, ` and ${names.length - 2} more`)}</span>;

function List({ title, heads, rows, empty }: { title: string; heads: [string, string?][]; rows: Row[]; empty: string }) {
  const [text, setText] = useState("");
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [asking, setAsking] = useState<Picked[] | null>(null);
  const needle = text.toLowerCase();
  const shown = rows.filter((r) => r.search.toLowerCase().includes(needle));
  // Something picked can get used, or be filtered out, meanwhile.
  const selection = shown.filter((r) => picked.has(r.item.id) && !r.used);
  const free = shown.filter((r) => !r.used);
  return (
    <div class="page">
      <header class="top">
        <h1>
          {title} <small>{rows.length}</small>
        </h1>
        <input type="search" placeholder={t("絞り込む", "Filter")} aria-label={t("絞り込む", "Filter")} value={text} onInput={(e) => setText(e.currentTarget.value)} />
        <button
          type="button"
          class="danger"
          disabled={selection.length === 0}
          onClick={() => setAsking(selection.map((r) => ({ ...r.item, gone: "" })))}
        >
          {selection.length > 0 ? t(`${selection.length} 件を削除…`, `Remove ${count(selection.length, "item")}…`) : t("削除…", "Remove…")}
        </button>
      </header>
      {rows.length === 0 ? (
        <Empty title={empty} />
      ) : (
        <div class="scroll">
          <table class="list">
            <thead>
              <tr>
                <th class="check">
                  <Check
                    label={t("使われていないものをすべて選ぶ", "Select everything unused")}
                    checked={free.length > 0 && selection.length === free.length}
                    some={selection.length > 0}
                    disabled={free.length === 0}
                    onChange={(on) => setPicked(new Set(on ? free.map((r) => r.item.id) : []))}
                  />
                </th>
                {heads.map(([h, cls]) => (
                  <th class={cls}>{h}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {shown.map((r) => (
                <tr key={r.item.id}>
                  <td class="check" title={r.used}>
                    <Check
                      label={r.item.name}
                      disabled={!!r.used}
                      checked={!r.used && picked.has(r.item.id)}
                      onChange={(on) => {
                        const next = new Set(picked);
                        if (on) next.add(r.item.id);
                        else next.delete(r.item.id);
                        setPicked(next);
                      }}
                    />
                  </td>
                  {r.cells.map((c, i) => (
                    <td class={heads[i][1]}>{c}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {asking && (
        <RemoveDialog
          items={asking}
          onClose={() => {
            setAsking(null);
            setPicked(new Set());
          }}
        />
      )}
    </div>
  );
}

const item = (i: Partial<Item> & Pick<Item, "kind" | "id" | "name">): Item => ({ size: -1, detail: "", data: false, running: false, ...i });

export function ContainersPage({ snap }: { snap: Snapshot }) {
  const [log, setLog] = useState<string>("");
  const [shell, setShell] = useState<string>("");
  const [busy, error, run] = useBusy();
  const all: Container[] = [...snap.loose, ...snap.projects.flatMap((p) => p.services.flatMap((s) => s.containers))];
  const shown = all.find((c) => c.id === log);
  const inside = all.find((c) => c.id === shell);
  const active = (c: Container) => c.state === "running" || c.state === "paused" || c.state === "restarting";
  const act = (c: Container, a: Action) => run(() => api.actOnContainer(c.id, a));
  return (
    <>
      {error && <p class="error floating">{error}</p>}
      <List
        title={t("コンテナ", "Containers")}
        empty={t("コンテナがありません", "There are no containers")}
        heads={[[t("名前", "Name")], [t("状態", "State")], [t("プロジェクト", "Project")], [t("イメージ", "Image")], [t("ポート", "Ports")], ["", "right"]]}
        rows={all.map((c) => ({
          item: item({ kind: "container", id: c.id, name: c.name }),
          used: active(c) ? t("動いています。止めると消せます", "It is running. Stop it to remove it") : "",
          search: [c.name, c.project, c.image].join(" "),
          cells: [
            <b>{c.name}</b>,
            <>
              <StateMark health={c.health} /> <small>{c.reason || c.status}</small>
            </>,
            <ProjectLink name={c.project} />,
            <code>{shortImage(c.image)}</code>,
            <Ports ports={c.ports} />,
            <span class="actions">
              <button type="button" aria-pressed={log === c.id} onClick={() => (setShell(""), setLog(log === c.id ? "" : c.id))}>
                {t("ログ", "Logs")}
              </button>
              <button type="button" aria-pressed={shell === c.id} disabled={c.state !== "running"} onClick={() => (setLog(""), setShell(c.id))}>
                {t("シェル", "Shell")}
              </button>
              <button type="button" disabled={busy} onClick={() => act(c, active(c) ? "stop" : "start")}>
                {active(c) ? t("停止", "Stop") : t("起動", "Start")}
              </button>
            </span>,
          ],
        }))}
      />
      {inside && <Shell key={shell} title={inside.name} containers={[inside]} onClose={() => setShell("")} />}
      {shown && (
        <section class="drawer" aria-label={t(`${shown.name} のログ`, `Logs of ${shown.name}`)}>
          <header>
            <h2>{t(`${shown.name} のログ`, `Logs of ${shown.name}`)}</h2>
            <button type="button" class="close" aria-label={t("閉じる", "Close")} onClick={() => setLog("")}>
              ×
            </button>
          </header>
          <Logs containers={[shown]} />
        </section>
      )}
    </>
  );
}

export function VolumesPage({ snap }: { snap: Snapshot }) {
  const [sizes, setSizes] = useState<Record<string, number> | null>(null);
  const key = snap.volumes.map((v) => v.name).join();
  useEffect(() => {
    let stopped = false;
    api.volumeSizes().then(
      (s) => !stopped && setSizes(s),
      () => !stopped && setSizes({}),
    );
    return () => {
      stopped = true;
    };
  }, [key]);
  return (
    <List
      title={t("ボリューム", "Volumes")}
      empty={t("ボリュームがありません", "There are no volumes")}
      heads={[[t("名前", "Name")], [t("プロジェクト", "Project")], [t("使っているコンテナ", "Used by")], [t("作成", "Created")], [t("容量", "Size"), "num"]]}
      rows={snap.volumes.map((v) => ({
        item: item({ kind: "volume", id: v.name, name: v.name, data: true, size: sizes?.[v.name] ?? -1 }),
        used: v.usedBy.length > 0 ? t("コンテナが使っています", "A container uses it") : "",
        search: [v.name, v.project].join(" "),
        cells: [
          <span class="long" title={v.name}>
            {v.anonymous ? `${t("(匿名)", "(anonymous) ")}${v.name.slice(0, 12)}` : v.name}
          </span>,
          <ProjectLink name={v.project} />,
          users(v.usedBy),
          known(v.created) ? ago(v.created) : "",
          sizes ? bytes(sizes[v.name] ?? -1) : "…",
        ],
      }))}
    />
  );
}

export function ImagesPage({ snap }: { snap: Snapshot }) {
  return (
    <List
      title={t("イメージ", "Images")}
      empty={t("イメージがありません", "There are no images")}
      heads={[[t("名前", "Name")], [t("使っているコンテナ", "Used by")], [t("作成", "Created")], [t("容量", "Size"), "num"]]}
      rows={snap.images.map((i) => ({
        item: item({ kind: "image", id: i.id, name: i.tags.join(", ") || i.id.slice(7, 19), size: i.size }),
        used: i.usedBy.length > 0 ? t("コンテナが使っています", "A container uses it") : "",
        search: i.tags.join(" "),
        cells: [
          i.tags.length > 0 ? <span class="long">{list(i.tags)}</span> : <span class="muted">{t("(タグなし)", "(untagged) ")}{i.id.slice(7, 19)}</span>,
          users(i.usedBy),
          ago(i.created),
          bytes(i.size),
        ],
      }))}
    />
  );
}

export function NetworksPage({ snap }: { snap: Snapshot }) {
  return (
    <List
      title={t("ネットワーク", "Networks")}
      empty={t("ネットワークがありません", "There are no networks")}
      heads={[[t("名前", "Name")], [t("プロジェクト", "Project")], [t("種類", "Driver")], [t("つながっているコンテナ", "Connected containers")]]}
      rows={snap.networks.map((n) => ({
        item: item({ kind: "network", id: n.id, name: n.name }),
        used: n.builtIn ? t("標準のネットワークです", "It is one of the built-in networks") : n.usedBy.length > 0 ? t("コンテナがつながっています", "Containers are connected") : "",
        search: [n.name, n.project].join(" "),
        cells: [
          <>
            {n.name}
            {n.projects.length > 1 && <span class="tag">{t(`${n.projects.length} プロジェクトで共有`, `shared by ${n.projects.length} projects`)}</span>}
          </>,
          <ProjectLink name={n.project} />,
          n.driver,
          users(n.usedBy),
        ],
      }))}
    />
  );
}
