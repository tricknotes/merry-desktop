// The logs of several containers in one stream (F-21, F-33).
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { count, t } from "../i18n";
import { api, type Container, type LogLine } from "./api";
import { message, Spinner } from "./ui";

const KEEP = 10000;
const EVERY = 1500;

const clock = (t: string): string => {
  const d = new Date(t);
  return d.toLocaleTimeString("ja-JP", { hour12: false });
};

export function Logs({ containers, only }: { containers: Container[]; only?: string }) {
  const [lines, setLines] = useState<LogLine[] | null>(null);
  const [error, setError] = useState("");
  const [text, setText] = useState("");
  const [service, setService] = useState(only ?? "");
  const [follow, setFollow] = useState(true);
  const box = useRef<HTMLDivElement>(null);

  const ids = containers.map((c) => c.id).sort();
  const key = ids.join();
  useEffect(() => setService(only ?? ""), [only]);
  useEffect(() => {
    let stopped = false;
    let timer = 0;
    let all: LogLine[] = [];
    const read = async () => {
      try {
        const last = all.at(-1)?.time ?? "";
        const more = await api.logs(ids, last, 300);
        if (stopped) return;
        if (more.length > 0 || last === "") {
          all = [...all, ...more].slice(-KEEP);
          setLines(all);
        }
        setError("");
      } catch (e) {
        if (!stopped) setError(message(e));
      }
      if (!stopped) timer = window.setTimeout(read, EVERY);
    };
    setLines(null);
    void read();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [key]);

  const byID = useMemo(() => new Map(containers.map((c) => [c.id, c])), [key]);
  const names = useMemo(() => [...new Set(containers.map((c) => c.service || c.name))].sort(), [key]);
  const replicas = useMemo(() => {
    const n = new Map<string, number>();
    for (const c of containers) n.set(c.service, (n.get(c.service) ?? 0) + 1);
    return n;
  }, [key]);
  const nameOf = (id: string): string => {
    const c = byID.get(id);
    if (!c) return "";
    const service = c.service || c.name;
    return (replicas.get(c.service) ?? 0) > 1 && c.service ? `${service}-${c.name.split("-").at(-1)}` : service;
  };
  const needle = text.toLowerCase();
  const shown = (lines ?? []).filter((l) => {
    const c = byID.get(l.container);
    return (!service || (c?.service || c?.name) === service) && (!needle || l.text.toLowerCase().includes(needle));
  });
  // Rows are heavy: the filter looks at everything, the page shows the newest.
  const rows = shown.slice(-2000);

  useLayoutEffect(() => {
    if (follow && box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [rows.length, rows.at(-1)?.time, follow, service, text]);

  return (
    <div class="logs">
      <div class="tools">
        {names.length > 1 && (
          <select aria-label={t("サービス", "Service")} value={service} onChange={(e) => setService(e.currentTarget.value)}>
            <option value="">{t("すべてのサービス", "All services")}</option>
            {names.map((n) => (
              <option value={n}>{n}</option>
            ))}
          </select>
        )}
        <input type="search" placeholder={t("ログを絞り込む", "Filter the logs")} aria-label={t("ログを絞り込む", "Filter the logs")} value={text} onInput={(e) => setText(e.currentTarget.value)} />
        <label class="switch">
          <input type="checkbox" checked={follow} onChange={(e) => setFollow(e.currentTarget.checked)} />
          {t("最新を追う", "Follow")}
        </label>
        <span class="muted">{t(`${shown.length} 行`, count(shown.length, "line"))}</span>
      </div>
      {error && <p class="error">{error}</p>}
      {!lines && !error && <Spinner>{t("ログを読んでいます", "Reading the logs")}</Spinner>}
      {lines && (
        <div
          class="log-lines"
          ref={box}
          tabIndex={0}
          role="log"
          onScroll={(e) => {
            const el = e.currentTarget;
            const bottom = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
            if (bottom !== follow) setFollow(bottom);
          }}
        >
          {rows.length === 0 && <p class="muted">{lines.length === 0 ? t("まだ何も出力されていません。", "Nothing was printed yet.") : t("一致する行がありません。", "No line matches.")}</p>}
          {rows.map((l) => (
            <div class={l.stderr ? "row stderr" : "row"} key={`${l.container}${l.time}${l.text}`}>
              <time title={l.time}>{clock(l.time)}</time>
              {names.length > 1 && <b class={`who w${names.indexOf(byID.get(l.container)?.service || byID.get(l.container)?.name || "") % 8}`}>{nameOf(l.container)}</b>}
              <span>{l.text.replace(/\x1b\[[0-9;?]*[A-Za-z]/g, "")}</span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
