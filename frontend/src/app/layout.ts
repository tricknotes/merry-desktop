// Turns a project into boxes and lines for the picture.
import { t } from "../i18n";
import dagre from "@dagrejs/dagre";
import type { Project, Service, Volume } from "./api";

export interface Box {
  id: string; // "s:<service>" or "v:<volume>"
  kind: "service" | "ghost" | "volume";
  label: string;
  service?: Service;
  volume?: string;
  x: number;
  y: number;
  w: number;
  h: number;
}
export interface Line {
  from: string;
  to: string;
  kind: "started" | "healthy" | "completed" | "mount" | "network" | "loop";
  points: { x: number; y: number }[];
}
export interface Picture {
  boxes: Box[];
  lines: Line[];
  width: number;
  height: number;
}

export const SERVICE = { w: 184, h: 66 };
export const VOLUME = { w: 148, h: 34 };

const KINDS: Record<string, Line["kind"]> = {
  service_healthy: "healthy",
  service_completed_successfully: "completed",
  loop: "loop", // of a workspace: closes a circle
  network: "network", // of a workspace: joined to the network, not a dependency
};

export function draw(project: Project, volumes: Volume[], showVolumes: boolean): Picture {
  const g = new dagre.graphlib.Graph();
  g.setGraph({ rankdir: "LR", nodesep: 20, ranksep: 52 });
  g.setDefaultEdgeLabel(() => ({}));
  const boxes = new Map<string, Box>();
  const lines: Line[] = [];
  const add = (box: Omit<Box, "x" | "y">) => {
    if (boxes.has(box.id)) return;
    boxes.set(box.id, { ...box, x: 0, y: 0 });
    g.setNode(box.id, { width: box.w, height: box.h });
  };
  const connect = (from: string, to: string, kind: Line["kind"]) => {
    if (g.hasEdge(from, to)) return;
    // A loop must not decide which box comes first.
    if (kind !== "loop") g.setEdge(from, to);
    lines.push({ from, to, kind, points: [] });
  };

  for (const s of project.services) add({ id: `s:${s.name}`, kind: s.absent ? "ghost" : "service", label: s.name, service: s, ...SERVICE });
  for (const s of project.services) {
    for (const d of s.dependsOn) {
      add({ id: `s:${d.service}`, kind: "ghost", label: d.service, ...SERVICE });
      connect(`s:${s.name}`, `s:${d.service}`, KINDS[d.condition] ?? "started");
    }
  }
  if (showVolumes) {
    const short = new Map(volumes.map((v) => [v.name, v]));
    for (const s of project.services) {
      for (const m of s.volumes) {
        if (m.type !== "volume") continue;
        const v = short.get(m.name);
        add({ id: `v:${m.name}`, kind: "volume", label: v?.anonymous ? t("(匿名)", "(anonymous)") : (v?.short ?? m.name), volume: m.name, ...VOLUME });
        connect(`s:${s.name}`, `v:${m.name}`, "mount");
      }
    }
  }
  dagre.layout(g);
  for (const box of boxes.values()) {
    const n = g.node(box.id);
    box.x = n.x;
    box.y = n.y;
  }
  for (const line of lines) {
    // From the right side to the left side, through the bends in between.
    const a = boxes.get(line.from)!;
    const b = boxes.get(line.to)!;
    if (line.kind === "loop") {
      // Back to the column before, below the line in the other direction.
      const low = { a: a.y + a.h / 4, b: b.y + b.h / 4 };
      line.points = a.x > b.x ? [{ x: a.x - a.w / 2, y: low.a }, { x: b.x + b.w / 2, y: low.b }] : [{ x: a.x + a.w / 2, y: low.a }, { x: b.x - b.w / 2, y: low.b }];
      continue;
    }
    const bends = (g.edge(line.from, line.to).points as { x: number; y: number }[]).slice(1, -1);
    const start = { x: a.x + a.w / 2, y: a.y };
    const end = { x: b.x - b.w / 2, y: b.y };
    line.points = [start, ...(bends.length > 1 ? bends : []).filter((p) => p.x > start.x + 8 && p.x < end.x - 8), end];
  }
  return fit([...boxes.values()], lines);
}

const MARGIN = 16;

/** The size that shows all of it. dagre leaves out the bends of the lines, which may go around the boxes. */
function fit(boxes: Box[], lines: Line[]): Picture {
  if (boxes.length === 0) return { boxes, lines, width: 0, height: 0 };
  const points = lines.flatMap((l) => l.points);
  const xs = [...boxes.flatMap((b) => [b.x - b.w / 2, b.x + b.w / 2]), ...points.map((p) => p.x)];
  const ys = [...boxes.flatMap((b) => [b.y - b.h / 2, b.y + b.h / 2]), ...points.map((p) => p.y)];
  const left = Math.min(...xs) - MARGIN;
  const top = Math.min(...ys) - MARGIN;
  return {
    boxes: boxes.map((b) => ({ ...b, x: b.x - left, y: b.y - top })),
    lines: lines.map((l) => ({ ...l, points: l.points.map((p) => ({ x: p.x - left, y: p.y - top })) })),
    width: Math.max(...xs) + MARGIN - left,
    height: Math.max(...ys) + MARGIN - top,
  };
}

/**
 * The services without a container that nothing with one needs, directly or
 * not. They are mostly of other profiles, and not a problem.
 */
export function spare(services: Service[]): Set<string> {
  const byName = new Map(services.map((s) => [s.name, s]));
  const needed = new Set<string>();
  const queue = services.filter((s) => !s.absent);
  while (queue.length > 0) {
    for (const d of queue.pop()!.dependsOn) {
      const s = byName.get(d.service);
      if (!s?.absent || needed.has(s.name)) continue;
      needed.add(s.name);
      queue.push(s);
    }
  }
  return new Set(services.filter((s) => s.absent && !needed.has(s.name)).map((s) => s.name));
}

/** Everything the box needs or that needs it, directly or not. */
export function related(lines: Line[], id: string): Set<string> {
  const out = new Set([id]);
  const walk = (next: (l: Line, at: string) => string | null) => {
    const queue = [id];
    const seen = new Set([id]);
    while (queue.length > 0) {
      const at = queue.pop()!;
      for (const l of lines) {
        const to = next(l, at);
        if (to && !seen.has(to)) {
          seen.add(to);
          out.add(to);
          queue.push(to);
        }
      }
    }
  };
  walk((l, at) => (l.from === at ? l.to : null));
  walk((l, at) => (l.to === at ? l.from : null));
  return out;
}

/** A smooth line through the points. */
export function path(points: { x: number; y: number }[]): string {
  if (points.length === 0) return "";
  const p = points.map(({ x, y }) => [Math.round(x), Math.round(y)] as const);
  let d = `M${p[0][0]} ${p[0][1]}`;
  for (let i = 1; i < p.length; i++) {
    const [x0, y0] = p[i - 1];
    const [x1, y1] = p[i];
    const mx = (x0 + x1) / 2;
    d += `C${mx} ${y0} ${mx} ${y1} ${x1} ${y1}`;
  }
  return d;
}
