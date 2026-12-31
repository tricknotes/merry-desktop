// How the load of a project went while its page was open (F-45).
import "../chart.css";
import { useEffect, useRef, useState } from "preact/hooks";
import { count, t } from "../i18n";
import { drawLineChart, type Series } from "../linechart";
import { api, type Container, type Project } from "./api";
import { bytes } from "./format";
import { EVERY, GAP, growth, MB, type Sample } from "./growth";

const KEEP = 30 * 60 * 1000;

// By container name, which stays when a service is created again. It outlives
// the tabs and pages, but not the window: nothing is stored.
const history = new Map<string, Sample[]>();

/** Measures the running containers of the project while its page is open. */
export function useUsage(project: Project | undefined): void {
  const running = project?.services.flatMap((s) => s.containers).filter((c) => c.state === "running") ?? [];
  const [, setTick] = useState(0);
  const key = running
    .map((c) => c.id)
    .sort()
    .join();
  useEffect(() => {
    if (!key) return;
    let stopped = false;
    let timer = 0;
    const read = async () => {
      try {
        const usage = await api.usages(running.map((c) => c.id));
        const time = Date.now();
        if (stopped) return;
        for (const c of running) {
          const u = usage[c.id];
          if (!u) continue;
          const old = (history.get(c.name) ?? []).filter((s) => s.time > time - KEEP);
          history.set(c.name, [...old, { time, cpu: u.cpuPercent, memory: u.memoryBytes }]);
        }
        for (const [name, samples] of history) if (samples.at(-1)!.time < time - KEEP) history.delete(name);
        setTick((n) => n + 1);
      } catch {
        // The numbers are extra; the connection state is shown elsewhere.
      }
      if (!stopped) timer = window.setTimeout(read, EVERY);
    };
    void read();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [key]);
}

export const samplesOf = (c: Container): Sample[] => history.get(c.name) ?? [];

/** The last sample, if the container still runs. */
export function lastOf(c: Container): Sample | undefined {
  const s = samplesOf(c).at(-1);
  return c.state === "running" && s && Date.now() - s.time < GAP ? s : undefined;
}

/** The memory of a container as a small line in the table. */
export function Sparkline({ samples, of }: { samples: Sample[]; of: "cpu" | "memory" }) {
  const W = 90;
  const H = 22;
  if (samples.length < 2) return <svg class="sparkline" width={W} height={H} aria-hidden="true" />;
  const end = samples.at(-1)!.time;
  const span = Math.max(end - samples[0].time, 60_000);
  const top = Math.max(...samples.map((s) => s[of]), of === "cpu" ? 5 : MB);
  let d = "";
  samples.forEach((s, i) => {
    const joined = i > 0 && s.time - samples[i - 1].time < GAP;
    d += `${joined ? "L" : "M"}${(W - 2 - ((end - s.time) / span) * (W - 4)).toFixed(1)},${(H - 2 - (s[of] / top) * (H - 4)).toFixed(1)}`;
  });
  return (
    <svg class="sparkline" width={W} height={H} aria-hidden="true">
      <path d={d} />
    </svg>
  );
}

/** Says which containers use more and more memory. */
export const growing = (containers: Container[]): string[] =>
  containers.flatMap((c) => {
    const g = lastOf(c) && growth(samplesOf(c));
    return g ? [t(`${c.name} のメモリが増え続けています(${g.minutes} 分で +${bytes(g.by)})`, `The memory of ${c.name} keeps growing (+${bytes(g.by)} in ${count(g.minutes, "minute")})`)] : [];
  });

function Chart({ title, containers, of }: { title: string; containers: Container[]; of: "cpu" | "memory" }) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const watch = new ResizeObserver(() => setWidth(box.current?.clientWidth ?? 0));
    if (box.current) watch.observe(box.current);
    return () => watch.disconnect();
  }, []);
  const last = Math.max(0, ...containers.map((c) => samplesOf(c).at(-1)?.time ?? 0));
  const names = containers.map((c) => c.name).join();
  useEffect(() => {
    // A drawing under the pointer stays, so that its values can be read.
    if (!box.current || width === 0 || box.current.matches(":hover")) return;
    // Samples of one round have the same time.
    const times = [...new Set(containers.flatMap((c) => samplesOf(c).map((s) => s.time)))].sort((a, b) => a - b);
    const shown: number[] = [];
    times.forEach((t, i) => {
      if (i > 0 && t - times[i - 1] >= GAP) shown.push(times[i - 1] + 1); // breaks the lines
      shown.push(t);
    });
    const series: Series[] = containers.map((c, i) => {
      const at = new Map(samplesOf(c).map((s) => [s.time, s[of]]));
      return { label: c.name.replace(`${c.project}-`, ""), color: `var(--series-${i + 1})`, values: shown.map((t) => at.get(t) ?? null) };
    });
    drawLineChart(box.current, { times: shown, series, format: of === "cpu" ? (v) => `${+v.toFixed(1)}%` : bytes, unit: of === "cpu" ? 1 : MB });
  }, [last, names, width, of]);
  return (
    <figure>
      <figcaption>{title}</figcaption>
      <div class="chart-box" ref={box} />
    </figure>
  );
}

const MOST = 7; // colors

/** The charts of one service. */
export function UsageCharts({ name, containers }: { name: string; containers: Container[] }) {
  const shown = containers.slice(0, MOST);
  return (
    <section class="usage" aria-label={t(`${name} の負荷の推移`, `Load of ${name} over time`)}>
      <h2>{t(`${name} の推移`, `${name} over time`)}</h2>
      {growing(containers).map((g) => (
        <p class="note">{g}</p>
      ))}
      {shown.some((c) => samplesOf(c).length > 1) ? (
        <div class="charts">
          <Chart title={t("メモリ", "Memory")} containers={shown} of="memory" />
          <Chart title={t("CPU(100% が 1 コア分)", "CPU (100% is one core)")} containers={shown} of="cpu" />
        </div>
      ) : (
        <p class="muted">{t("測っています。動いているコンテナの値が、5 秒ごとに増えます。", "Measuring. Running containers get a new value every 5 seconds.")}</p>
      )}
      {containers.length > MOST && <p class="muted">{t(`はじめの ${MOST} 個のコンテナだけを描いています。`, `Only the first ${MOST} containers are drawn.`)}</p>}
      <p class="muted">{t("このプロジェクトの画面を開いている間の、最近 30 分です。保存はしません。", "The last 30 minutes, while a page of this project was open. Nothing is stored.")}</p>
    </section>
  );
}
