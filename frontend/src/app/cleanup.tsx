// What could be removed, and why (F-34).
import { useEffect, useMemo, useState } from "preact/hooks";
import { count, t } from "../i18n";
import { api, type Group, type Item, type Section } from "./api";
import { bytes, KIND_LABEL, shortDir } from "./format";
import { countByKind, KeptList, RemoveDialog, totalSize, type Picked } from "./remove";
import { Check, Empty, message, Spinner } from "./ui";

const amount = (items: Item[]): string => t(`${items.length} 件・約 ${bytes(totalSize(items))}`, `${count(items.length, "item")} · about ${bytes(totalSize(items))}`);

const keyOf = (i: Item): string => `${i.kind} ${i.id}`;

export function CleanupPage({ engine }: { engine: string }) {
  const [sections, setSections] = useState<Section[] | null>(null);
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [error, setError] = useState("");
  const [asking, setAsking] = useState(false);
  const [round, setRound] = useState(0);

  useEffect(() => {
    let stopped = false;
    setSections(null);
    setError("");
    api.cleanupPlan().then(
      ({ sections }) => {
        if (stopped) return;
        setSections(sections);
        setPicked(new Set(sections.filter((s) => s.preselect).flatMap((s) => s.groups.flatMap((g) => g.items.map(keyOf)))));
      },
      (e) => !stopped && setError(message(e)),
    );
    return () => {
      stopped = true;
    };
  }, [engine, round]);

  const all = useMemo<Picked[]>(
    () =>
      (sections ?? []).flatMap((s) =>
        s.groups.flatMap((g) => g.items.map((i) => ({ ...i, gone: s.id === "gone" || s.id === "running" ? g.project : "" }))),
      ),
    [sections],
  );
  const selection = all.filter((i) => picked.has(keyOf(i)));
  const set = (items: Item[], on: boolean) => {
    const next = new Set(picked);
    for (const i of items) {
      if (on) next.add(keyOf(i));
      else next.delete(keyOf(i));
    }
    setPicked(next);
  };

  return (
    <div class="page cleanup">
      <header class="top">
        <div>
          <h1>{t("かたづけ", "Clean up")}</h1>
          <p class="muted">{t("消してよいと確かめられたものだけを、はじめから選んであります。", "Only what is certain to be safe to remove is selected at first.")}</p>
        </div>
        <button type="button" disabled={!sections && !error} onClick={() => setRound(round + 1)}>
          {t("調べ直す", "Check again")}
        </button>
      </header>
      {error && (
        <p class="error" role="alert">
          {error}
        </p>
      )}
      {!sections && !error && <Spinner>{t("不要なものを探し、容量を測っています", "Looking for unused resources and measuring their size")}</Spinner>}
      {sections?.length === 0 && (
        <Empty title={t("かたづけるものはありません", "There is nothing to clean up")}>
          <p>{t("不要なコンテナ、ボリューム、イメージは見つかりませんでした。", "No unused containers, volumes or images were found.")}</p>
        </Empty>
      )}
      {sections?.map((s) => (
        <section class="reason">
          <h2>
            {s.title}
            <small>
              {amount(s.groups.flatMap((g) => g.items))}
            </small>
          </h2>
          <p class="muted">{s.why}</p>
          {s.groups.map((g) => (
            <GroupRow group={g} picked={picked} set={set} />
          ))}
        </section>
      ))}
      {sections && sections.length > 0 && (
        <footer class="bar">
          <span>
            {selection.length > 0 ? (
              <>
                <b>
                  {amount(selection)}
                </b>{" "}
                <small>{countByKind(selection)}</small>
              </>
            ) : (
              t("消すものを選んでください", "Choose what to remove")
            )}
          </span>
          <button type="button" class="primary" disabled={selection.length === 0} onClick={() => setAsking(true)}>
            {t("確認して削除", "Review and remove")}
          </button>
        </footer>
      )}
      {asking && (
        <RemoveDialog
          items={selection}
          onClose={(removed) => {
            setAsking(false);
            if (removed) setRound(round + 1);
          }}
        />
      )}
    </div>
  );
}

function GroupRow({ group: g, picked, set }: { group: Group; picked: Set<string>; set: (items: Item[], on: boolean) => void }) {
  const [open, setOpen] = useState(false);
  const on = g.items.filter((i) => picked.has(keyOf(i))).length;
  return (
    <div class="group">
      <div class="head" onClick={() => setOpen(!open)}>
        <Check label={g.title} checked={on === g.items.length} some={on > 0} onChange={(v) => set(g.items, v)} />
        <button type="button" class="title" aria-expanded={open}>
          <b>{g.title}</b>
          <small>{g.detail.replace(/(^|[\s:、])(\/(?:home|Users)\/[^\s、(]+|\/root\/[^\s、(]+)/g, (_, pre: string, dir: string) => pre + shortDir(dir))}</small>
        </button>
        <span class="what">{countByKind(g.items)}</span>
        <span class="size">{g.items.some((i) => i.size >= 0) ? bytes(totalSize(g.items)) : ""}</span>
        <span class={open ? "caret open" : "caret"} aria-hidden="true" />
      </div>
      {open && (
        <ul>
          {g.items.map((i) => (
            <li>
              <label>
                <Check label={i.name} checked={picked.has(keyOf(i))} onChange={(v) => set([i], v)} />
                <span class="kind">{KIND_LABEL[i.kind]}</span>
                <span class="name" title={i.name}>
                  {i.name}
                </span>
                <small>{i.detail}</small>
                <span class="size">{i.size >= 0 ? bytes(i.size) : ""}</span>
              </label>
            </li>
          ))}
        </ul>
      )}
      {open && <KeptList group={g} />}
    </div>
  );
}
