// The picture of a project (F-32).
import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { count, list, t } from "../i18n";
import type { Project, Volume } from "./api";
import { HEALTH_LABEL, UNCHECKED_LABEL, publicPorts, shortImage } from "./format";
import { draw, path, related, spare, type Box } from "./layout";
import { StateMark } from "./ui";

const clip = (s: string, n: number): string => (s.length > n ? `${s.slice(0, n - 1)}…` : s);

export function Graph(props: { project: Project; volumes: Volume[]; selected: string; onSelect: (id: string) => void; sub?: Record<string, string> }) {
  const { volumes, selected, onSelect } = props;
  // With sub, the boxes are projects, and it is the second line of each.
  const [showVolumes, setShowVolumes] = useState(!props.sub);
  const [showSpare, setShowSpare] = useState(false);
  const extra = useMemo(() => spare(props.project.services), [props.project]);
  // One that is selected elsewhere on the page has to be in the picture.
  const project = {
    ...props.project,
    services: props.project.services.filter((s) => showSpare || !extra.has(s.name) || `s:${s.name}` === selected),
  };
  const [network, setNetwork] = useState("");
  const [hover, setHover] = useState("");
  // The layout only changes with the shape of the project, not with its state.
  const shape = JSON.stringify([
    showVolumes,
    project.services.map((s) => [s.name, s.absent, s.dependsOn, s.volumes.map((v) => v.name)]),
  ]);
  const picture = useMemo(() => draw(project, volumes, showVolumes), [project.name, shape]);
  const services = new Map(project.services.map((s) => [s.name, s]));
  const networks = [...new Set(project.services.flatMap((s) => s.networks))].sort();

  const focus = hover || selected;
  const near = useMemo(
    () => (focus && picture.boxes.some((b) => b.id === focus) ? related(picture.lines, focus) : null),
    [picture, focus],
  );
  const lit = (b: Box): boolean => {
    if (network) return b.kind === "service" && !!services.get(b.label)?.networks.includes(network);
    return !near || near.has(b.id);
  };

  // Zoom and pan. "fit" follows the size of the window.
  const area = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ w: 800, h: 480 });
  const [view, setView] = useState<{ x: number; y: number; k: number } | null>(null);
  useEffect(() => {
    const el = area.current!;
    const measure = () => setSize({ w: el.clientWidth, h: el.clientHeight });
    measure();
    const o = new ResizeObserver(measure);
    o.observe(el);
    return () => o.disconnect();
  }, []);
  useEffect(() => setView(null), [picture]);
  const fitK = Math.min(size.w / picture.width, size.h / picture.height, 1.1);
  const fit = { k: fitK, x: (size.w - picture.width * fitK) / 2, y: (size.h - picture.height * fitK) / 2 };
  // With something selected, stay readable and keep it in sight.
  const at = picture.boxes.find((b) => b.id === selected);
  const readable = Math.max(fitK, 0.8);
  const place = (length: number, room: number, center: number) =>
    length * readable <= room ? (room - length * readable) / 2 : Math.min(0, Math.max(room - length * readable, room / 2 - center * readable));
  const v = view ?? (at && readable > fitK ? { k: readable, x: place(picture.width, size.w, at.x), y: place(picture.height, size.h, at.y) } : fit);
  const zoom = (factor: number, cx = size.w / 2, cy = size.h / 2) => {
    const k = Math.min(2.5, Math.max(0.2, v.k * factor));
    setView({ k, x: cx - ((cx - v.x) * k) / v.k, y: cy - ((cy - v.y) * k) / v.k });
  };
  const drag = useRef<{ x: number; y: number; moved: boolean } | null>(null);

  const mounted = picture.boxes.some((b) => b.kind === "volume");
  return (
    <div class="graph">
      <div class="graph-tools">
        {networks.length > 1 && (
          <span class="chips" role="group" aria-label={t("ネットワークで絞り込む", "Filter by network")}>
            {networks.map((n, i) => (
              <button
                type="button"
                class={network === n ? "chip on" : "chip"}
                aria-pressed={network === n}
                onClick={() => setNetwork(network === n ? "" : n)}
                title={n}
              >
                <i class={`net n${i % 6}`} />
                {n.replace(`${project.name}_`, "")}
              </button>
            ))}
          </span>
        )}
        {!props.sub && (
          <label class="switch">
            <input type="checkbox" checked={showVolumes} onChange={(e) => setShowVolumes(e.currentTarget.checked)} />
            {t("ボリューム", "Volumes")}
          </label>
        )}
        {extra.size > 0 && (
          <label class="switch" title={list([...extra])}>
            <input type="checkbox" checked={showSpare} onChange={(e) => setShowSpare(e.currentTarget.checked)} />
            {t(`未作成のサービス ${extra.size} 件`, `${count(extra.size, "service")} not created`)}
          </label>
        )}
        <span class="zoom">
          <button type="button" aria-label={t("縮小", "Zoom out")} onClick={() => zoom(1 / 1.25)}>
            −
          </button>
          <button type="button" onClick={() => setView(null)}>
            {t("全体", "Fit")}
          </button>
          <button type="button" aria-label={t("拡大", "Zoom in")} onClick={() => zoom(1.25)}>
            ＋
          </button>
        </span>
      </div>
      <div
        class="canvas"
        ref={area}
        onWheel={(e) => {
          if (!e.ctrlKey && !e.metaKey && Math.abs(e.deltaY) < Math.abs(e.deltaX)) return;
          e.preventDefault();
          const r = e.currentTarget.getBoundingClientRect();
          zoom(e.deltaY < 0 ? 1.1 : 1 / 1.1, e.clientX - r.left, e.clientY - r.top);
        }}
        onPointerDown={(e) => {
          drag.current = { x: e.clientX, y: e.clientY, moved: false };
        }}
        onPointerMove={(e) => {
          const d = drag.current;
          if (!d || e.buttons === 0) return;
          const dx = e.clientX - d.x;
          const dy = e.clientY - d.y;
          if (!d.moved && Math.abs(dx) + Math.abs(dy) < 4) return;
          drag.current = { x: e.clientX, y: e.clientY, moved: true };
          setView({ k: v.k, x: v.x + dx, y: v.y + dy });
        }}
        onClick={() => {
          if (!drag.current?.moved) onSelect("");
        }}
      >
        <svg width={size.w} height={size.h} role="group" aria-label={t(`${project.name} の図`, `Graph of ${project.name}`)}>
          <defs>
            <marker id="arrow" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto">
              <path d="M0 0.8 7 4 0 7.2z" />
            </marker>
          </defs>
          <g transform={`translate(${v.x} ${v.y}) scale(${v.k})`}>
            {picture.lines.map((l) => {
              const on = network ? false : !near || (near.has(l.from) && near.has(l.to));
              const broken = l.to.startsWith("s:") && services.get(l.to.slice(2))?.health === "failed";
              return (
                <path
                  class={`line ${l.kind}${broken ? " broken" : ""}${on ? "" : " dim"}`}
                  d={path(l.points)}
                  marker-end={l.kind === "mount" || l.kind === "network" ? undefined : "url(#arrow)"}
                />
              );
            })}
            {picture.boxes.map((b) => {
              const s = services.get(b.label);
              const common = {
                transform: `translate(${b.x - b.w / 2} ${b.y - b.h / 2})`,
                tabIndex: 0,
                role: "button" as const,
                "aria-pressed": selected === b.id,
                onClick: (e: MouseEvent) => {
                  e.stopPropagation();
                  if (!drag.current?.moved) onSelect(selected === b.id ? "" : b.id);
                },
                onKeyDown: (e: KeyboardEvent) => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault();
                    onSelect(selected === b.id ? "" : b.id);
                  }
                },
                onMouseEnter: () => setHover(b.id),
                onMouseLeave: () => setHover(""),
              };
              const cls = `box ${b.kind}${lit(b) ? "" : " dim"}${selected === b.id ? " selected" : ""}`;
              if (b.kind === "volume") {
                return (
                  <g {...common} class={cls} aria-label={t(`ボリューム ${b.label}`, `volume ${b.label}`)}>
                    <title>{b.volume}</title>
                    <rect width={b.w} height={b.h} rx={b.h / 2} />
                    <path class="disk" d="M14 12.5c0-3.4 12-3.4 12 0v9c0 3.4-12 3.4-12 0z M14 12.5c0 3.4 12 3.4 12 0" />
                    <text x="34" y={b.h / 2 + 4}>
                      {clip(b.label, 17)}
                    </text>
                  </g>
                );
              }
              if (b.kind === "ghost" || !s) {
                return (
                  <g {...common} class={cls} aria-label={`${b.label}: ${t("まだ作られていません", "not created yet")}`}>
                    <rect width={b.w} height={b.h} rx="8" />
                    <text class="name" x="14" y="28">
                      {clip(b.label, 21)}
                    </text>
                    <text class="sub" x="14" y="47">
                      {t("まだ作られていません", "not created yet")}
                    </text>
                  </g>
                );
              }
              const state = s.unchecked && s.health === "ok" ? UNCHECKED_LABEL : HEALTH_LABEL[s.health];
              const count = s.containers.filter((c) => !c.oneOff).length;
              const ports = publicPorts(s.ports).map((p) => `:${p.public}`);
              const sub = props.sub ? (props.sub[s.name] ?? "") : ports.length > 0 ? ports.join(" ") : shortImage(s.image);
              return (
                <g {...common} class={`${cls} ${s.health}`} aria-label={`${s.name}: ${state} ${s.reason}`}>
                  <title>{[`${s.name}: ${state}`, s.reason, s.image].filter(Boolean).join("\n")}</title>
                  <rect width={b.w} height={b.h} rx="8" />
                  <rect class="bar" width="5" height={b.h - 16} x="0" y="8" rx="2.5" />
                  <g transform="translate(14 13)">
                    <StateMark health={s.health} size={18} />
                  </g>
                  <text class="name" x="39" y="27">
                    {clip(s.name, count > 1 ? 13 : 16)}
                  </text>
                  {count > 1 && (
                    <text class="count" x={b.w - 12} y="27" text-anchor="end">
                      ×{count}
                    </text>
                  )}
                  <text class={ports.length > 0 && !props.sub ? "sub ports" : "sub"} x="14" y="51">
                    {clip(sub, networks.length > 1 ? 19 : 24)}
                  </text>
                  {networks.length > 1 &&
                    networks
                      .filter((n) => s.networks.includes(n))
                      .map((n, i) => (
                        <circle class={`net n${networks.indexOf(n) % 6}`} cx={b.w - 14 - i * 11} cy={b.h - 15} r="4">
                          <title>{n}</title>
                        </circle>
                      ))}
                </g>
              );
            })}
          </g>
        </svg>
      </div>
      {!props.sub && <p class="legend">
        <span>
          <svg width="26" height="8">
            <path class="line started" d="M0 4H26" />
          </svg>
          {t("起動を待つ", "waits for start")}
        </span>
        <span>
          <svg width="26" height="8">
            <path class="line healthy" d="M0 4H26" />
          </svg>
          {t("正常になるのを待つ", "waits until healthy")}
        </span>
        <span>
          <svg width="26" height="8">
            <path class="line completed" d="M0 4H26" />
          </svg>
          {t("完了を待つ", "waits until finished")}
        </span>
        {mounted && (
          <span>
            <svg width="26" height="8">
              <path class="line mount" d="M0 4H26" />
            </svg>
            {t("ボリュームを使う", "uses a volume")}
          </span>
        )}
      </p>}
    </div>
  );
}
