import { t } from "./i18n";
import { call } from "./native";
import { drawLineChart, type Series } from "./linechart";

interface ProjectUsage {
  project: string;
  containers: number;
  cpuPercent: number;
  memoryBytes: number;
}

interface ContainerUsage {
  id: string;
  name: string;
  project: string;
  cpuPercent: number;
  memoryBytes: number;
}

interface Usage {
  projects: ProjectUsage[] | null;
  containers: ContainerUsage[] | null;
  memoryBytes: number;
  memTotalBytes: number;
}

const table = document.querySelector<HTMLTableElement>("#usage")!;
const body = table.querySelector("tbody")!;
const messageEl = document.querySelector<HTMLParagraphElement>("#usage-message")!;
const refreshEl = document.querySelector<HTMLButtonElement>("#usage-refresh")!;

/** How often the table refreshes while the window is visible. */
const INTERVAL_MS = 10_000;

const chartsEl = document.querySelector<HTMLDivElement>("#usage-charts")!;
const legendEl = document.querySelector<HTMLUListElement>("#usage-legend")!;
legendEl.ariaLabel = t("コンテナ", "Containers");
const cpuChartEl = document.querySelector<HTMLDivElement>("#usage-cpu-chart")!;
const memChartEl = document.querySelector<HTMLDivElement>("#usage-memory-chart")!;

/** The charts show this much history, gathered while the window is open. */
const HISTORY_MS = 30 * 60_000;
/** Named series; later containers are summed into one "other" series. */
const NAMED_SLOTS = 7;
const OTHER = t("その他", "Others");

interface Sample {
  t: number;
  byName: Map<string, { cpu: number; mem: number }>;
}

const history: Sample[] = [];
/** A container keeps its color while the window is open (slot 1..7, 0 = other). */
const slotOf = new Map<string, number>();

function slot(name: string): number {
  let s = slotOf.get(name);
  if (s === undefined) {
    s = slotOf.size < NAMED_SLOTS ? slotOf.size + 1 : 0;
    slotOf.set(name, s);
  }
  return s;
}

const colorOf = (s: number): string => (s === 0 ? "var(--series-other)" : `var(--series-${s})`);

function record(u: Usage): void {
  const now = Date.now();
  const byName = new Map<string, { cpu: number; mem: number }>();
  for (const c of u.containers ?? []) {
    const name = slot(c.name) === 0 ? OTHER : c.name;
    const cur = byName.get(name) ?? { cpu: 0, mem: 0 };
    byName.set(name, { cpu: cur.cpu + c.cpuPercent, mem: cur.mem + c.memoryBytes });
  }
  history.push({ t: now, byName });
  while (history.length > 0 && history[0].t < now - HISTORY_MS) history.shift();
}

function drawCharts(): void {
  const names = [...slotOf.entries()]
    .filter(([name, s]) => s !== 0 && history.some((h) => h.byName.has(name)))
    .sort((a, b) => a[1] - b[1])
    .map(([name]) => name);
  if (history.some((h) => h.byName.has(OTHER))) names.push(OTHER);
  chartsEl.hidden = history.length === 0;
  if (history.length === 0) return;

  const times = history.map((h) => h.t);
  const series = (pick: "cpu" | "mem"): Series[] =>
    names.map((name) => ({
      label: name,
      color: colorOf(name === OTHER ? 0 : slot(name)),
      values: history.map((h) => h.byName.get(name)?.[pick] ?? null),
    }));
  legendEl.replaceChildren(
    ...names.map((name) => {
      const li = document.createElement("li");
      const swatch = document.createElement("span");
      swatch.className = "swatch";
      swatch.style.background = colorOf(name === OTHER ? 0 : slot(name));
      li.append(swatch, name);
      return li;
    }),
  );
  drawLineChart(cpuChartEl, {
    times,
    series: series("cpu"),
    format: (v) => `${Math.round(v)}%`,
    unit: 10,
  });
  drawLineChart(memChartEl, {
    times,
    series: series("mem"),
    format: (v) => (v === 0 ? "0" : formatBytes(v)),
    unit: 2 ** 20,
  });
}

function formatBytes(n: number): string {
  if (n >= 2 ** 30) return `${(n / 2 ** 30).toFixed(1)} GiB`;
  if (n >= 2 ** 20) return `${Math.round(n / 2 ** 20)} MiB`;
  return `${Math.round(n / 2 ** 10)} KiB`;
}

function row(cells: string[]): HTMLTableRowElement {
  const tr = document.createElement("tr");
  for (const text of cells) {
    const td = document.createElement("td");
    td.textContent = text;
    tr.append(td);
  }
  return tr;
}

function render(u: Usage): void {
  const projects = u.projects ?? [];
  table.hidden = projects.length === 0;
  body.replaceChildren(
    ...projects.map((p) =>
      row([
        p.project === "" ? t("(Compose 以外)", "(outside Compose)") : p.project,
        String(p.containers),
        `${p.cpuPercent.toFixed(1)}%`,
        formatBytes(p.memoryBytes),
      ]),
    ),
  );
  if (projects.length === 0) {
    messageEl.textContent = t("動いているコンテナはありません。", "No containers are running.");
  } else if (u.memTotalBytes > 0) {
    const share = Math.round((u.memoryBytes / u.memTotalBytes) * 100);
    messageEl.textContent = t(
      `合計 ${formatBytes(u.memoryBytes)}(VM のメモリ ${formatBytes(u.memTotalBytes)} の ${share}%)。CPU は 100% が 1 コア分です。`,
      `${formatBytes(u.memoryBytes)} in total (${share}% of the ${formatBytes(u.memTotalBytes)} of the VM). 100% CPU is one core.`,
    );
  } else {
    messageEl.textContent = "";
  }
}

async function refresh(): Promise<void> {
  refreshEl.disabled = true;
  try {
    const u = await call<Usage>("ProjectUsage");
    render(u);
    record(u);
    drawCharts();
  } catch (error) {
    table.hidden = true;
    messageEl.textContent = `${t("取得できませんでした", "Could not measure")}: ${String(error)}`;
  } finally {
    refreshEl.disabled = false;
  }
}

export function initUsage(): void {
  window.addEventListener("resize", drawCharts);
  refreshEl.addEventListener("click", () => void refresh());
  void refresh();
  setInterval(() => {
    if (document.visibilityState === "visible") void refresh();
  }, INTERVAL_MS);
}
