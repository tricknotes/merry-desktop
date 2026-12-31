import { locale, t } from "./i18n";

/**
 * A small SVG line chart with a shared time axis, a crosshair and a tooltip.
 * Colors come from the categorical palette in chart.css (--series-1 .. 8,
 * --series-other), so they follow light and dark mode.
 */

export interface Series {
  label: string;
  /** CSS color, normally var(--series-N). */
  color: string;
  /** One value per time; null where the series has no value (not running). */
  values: (number | null)[];
}

export interface ChartOptions {
  /** Unix milliseconds, oldest first; one per value of every series. */
  times: number[];
  series: Series[];
  format: (v: number) => string;
  /** The smallest step between grid lines; steps are 1, 2 or 5 times a power of ten of it. */
  unit: number;
}

const SVG = "http://www.w3.org/2000/svg";
const HEIGHT = 170;
const TOP = 8;
const BOTTOM = 22;
const LEFT = 64;
/** Room for direct labels at the line ends (only with few series). */
const LABELS_RIGHT = 120;
const PLAIN_RIGHT = 12;
const MAX_DIRECT_LABELS = 4;

function el<K extends keyof SVGElementTagNameMap>(name: K, attrs: Record<string, string | number>): SVGElementTagNameMap[K] {
  const e = document.createElementNS(SVG, name);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, String(v));
  return e;
}

const clock = (t: number): string =>
  new Date(t).toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit" });

/** The grid step: 1, 2 or 5 times a power of ten of unit, at most 5 steps up to max. */
function niceStep(max: number, unit: number): number {
  for (let p = unit; ; p *= 10) {
    for (const m of [1, 2, 5]) if (max <= 5 * m * p) return m * p;
  }
}

/** Draws the chart into box, replacing what was there. */
export function drawLineChart(box: HTMLElement, opts: ChartOptions): void {
  const { times, series } = opts;
  const width = Math.max(box.clientWidth, 320);
  const direct = series.length <= MAX_DIRECT_LABELS;
  const right = width - (direct ? LABELS_RIGHT : PLAIN_RIGHT);
  const bottom = HEIGHT - BOTTOM;

  let max = 0;
  for (const s of series) for (const v of s.values) if (v !== null && v > max) max = v;
  const step = niceStep(max, opts.unit);
  const top = Math.max(Math.ceil(max / step), 1) * step;
  const t0 = times[0] ?? 0;
  const t1 = times[times.length - 1] ?? t0;
  const x = (t: number): number => (t1 === t0 ? right : LEFT + ((t - t0) / (t1 - t0)) * (right - LEFT));
  const y = (v: number): number => bottom - (v / top) * (bottom - TOP);

  const svg = el("svg", { width, height: HEIGHT, viewBox: `0 0 ${width} ${HEIGHT}`, class: "line-chart" });

  // Recessive grid with the y values; the baseline is a little stronger.
  for (let i = 0; i <= Math.round(top / step); i++) {
    const v = step * i;
    const gy = y(v);
    svg.append(el("line", { x1: LEFT, x2: right, y1: gy, y2: gy, class: i === 0 ? "axis" : "grid" }));
    const label = el("text", { x: LEFT - 6, y: gy + 4, "text-anchor": "end", class: "tick" });
    label.textContent = opts.format(v);
    svg.append(label);
  }
  if (times.length > 0) {
    for (const [t, anchor] of [[t0, "start"], [t1, "end"]] as const) {
      const label = el("text", { x: x(t), y: HEIGHT - 6, "text-anchor": anchor, class: "tick" });
      label.textContent = clock(t);
      svg.append(label);
    }
  }

  // Lines, broken where a series has no value; a lone point is a dot.
  for (const s of series) {
    let d = "";
    let run = 0;
    s.values.forEach((v, i) => {
      if (v === null) {
        run = 0;
        return;
      }
      d += `${run === 0 ? "M" : "L"}${x(times[i]).toFixed(1)},${y(v).toFixed(1)}`;
      if (run === 0 && (i + 1 >= s.values.length || s.values[i + 1] === null)) {
        svg.append(el("circle", { cx: x(times[i]), cy: y(v), r: 4, fill: s.color, class: "dot" }));
      }
      run++;
    });
    if (d) svg.append(el("path", { d, style: `stroke: ${s.color}`, class: "line" }));
  }

  // Direct labels at the line ends, spread so they do not overlap.
  if (direct) {
    const ends = series
      .map((s) => ({ s, v: s.values[s.values.length - 1] }))
      .filter((e): e is { s: Series; v: number } => e.v !== null && e.v !== undefined)
      .map((e) => ({ label: e.s.label, y: y(e.v) }))
      .sort((a, b) => a.y - b.y);
    // Push down to keep 13px apart, then back up from the baseline.
    const ys = ends.map((e) => e.y);
    for (let i = 1; i < ys.length; i++) ys[i] = Math.max(ys[i], ys[i - 1] + 13);
    for (let i = ys.length - 1; i >= 0; i--) ys[i] = Math.min(ys[i], i === ys.length - 1 ? bottom : ys[i + 1] - 13);
    ends.forEach((e, i) => {
      const label = el("text", { x: right + 6, y: ys[i] + 4, class: "end-label" });
      label.textContent = e.label.length > 16 ? e.label.slice(0, 15) + "…" : e.label;
      svg.append(label);
    });
  }

  // Hover: a crosshair at the nearest time and a tooltip with every value.
  const cross = el("line", { x1: 0, x2: 0, y1: TOP, y2: bottom, class: "crosshair", visibility: "hidden" });
  svg.append(cross);
  const hit = el("rect", { x: LEFT, y: 0, width: Math.max(right - LEFT, 1), height: HEIGHT, class: "hit" });
  svg.append(hit);
  const tip = document.createElement("div");
  tip.className = "chart-tip";
  tip.hidden = true;

  const hide = (): void => {
    cross.setAttribute("visibility", "hidden");
    tip.hidden = true;
  };
  hit.addEventListener("pointerleave", hide);
  hit.addEventListener("pointermove", (ev) => {
    if (times.length === 0) return;
    const px = ev.offsetX;
    let best = 0;
    for (let i = 1; i < times.length; i++) {
      if (Math.abs(x(times[i]) - px) < Math.abs(x(times[best]) - px)) best = i;
    }
    const cx = x(times[best]);
    cross.setAttribute("x1", String(cx));
    cross.setAttribute("x2", String(cx));
    cross.setAttribute("visibility", "visible");
    const rows = series
      .map((s) => ({ s, v: s.values[best] }))
      .filter((r): r is { s: Series; v: number } => r.v !== null && r.v !== undefined)
      .sort((a, b) => b.v - a.v);
    const head = document.createElement("div");
    head.className = "chart-tip-time";
    head.textContent = new Date(times[best]).toLocaleTimeString(locale());
    tip.replaceChildren(
      head,
      ...rows.map((r) => {
        const line = document.createElement("div");
        const swatch = document.createElement("span");
        swatch.className = "swatch";
        swatch.style.background = r.s.color;
        line.append(swatch, `${r.s.label}  ${opts.format(r.v)}`);
        return line;
      }),
    );
    if (rows.length === 0) tip.append(t("動いているコンテナなし", "no running containers"));
    tip.hidden = false;
    const left = cx + 12 + tip.offsetWidth > width ? cx - 12 - tip.offsetWidth : cx + 12;
    tip.style.left = `${left}px`;
    tip.style.top = `${TOP}px`;
  });

  box.replaceChildren(svg, tip);
}
