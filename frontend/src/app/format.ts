import type { Health, Kind, Need, Port, Project } from "./api";

export const HEALTH_LABEL: Record<Health, string> = {
  ok: "正常",
  starting: "準備中",
  warning: "注意",
  failed: "異常",
  done: "完了",
  stopped: "停止",
};

/** Of a container that runs, when nothing tells about the program inside. */
export const UNCHECKED_LABEL = "動作中(healthcheck なし)";

export const KIND_LABEL: Record<Kind, string> = {
  container: "コンテナ",
  volume: "ボリューム",
  network: "ネットワーク",
  image: "イメージ",
  buildCache: "ビルドキャッシュ",
};

/** Sizes in decimal units, as the docker CLI prints them. */
export function bytes(n: number): string {
  if (n < 0) return "";
  if (n < 1000) return `${n} B`;
  const units = ["kB", "MB", "GB", "TB"];
  let u = -1;
  do {
    n /= 1000;
    u++;
  } while (n >= 999.5 && u < units.length - 1);
  return `${n < 10 ? n.toFixed(1) : Math.round(n)} ${units[u]}`;
}

/** Zero times of Go are in the year 1. */
export const known = (time: string): boolean => new Date(time).getTime() > 0;

export function ago(time: string, now = Date.now()): string {
  if (!known(time)) return "";
  const s = Math.max(0, (now - new Date(time).getTime()) / 1000);
  if (s < 60) return "たった今";
  if (s < 3600) return `${Math.floor(s / 60)} 分前`;
  if (s < 86400) return `${Math.floor(s / 3600)} 時間前`;
  return `${Math.floor(s / 86400)} 日前`;
}

export function duration(seconds: number): string {
  if (seconds < 60) return `${seconds.toFixed(1)} 秒`;
  return `${Math.floor(seconds / 60)} 分 ${Math.floor(seconds % 60)} 秒`;
}

/** What the project is linked to and cannot use now. */
export const unmet = (p: Project): Need[] => p.needs.filter((n) => n.progress !== "ready");

export const publicPorts = (ports: Port[]): Port[] => ports.filter((p) => p.public > 0);

/** Where a browser on this machine reaches a published port. */
export function portURL(p: Port): string {
  const host = p.ip === "" || p.ip === "0.0.0.0" || p.ip === "127.0.0.1" ? "localhost" : p.ip.includes(":") ? `[${p.ip}]` : p.ip;
  return `${p.private === 443 || p.private === 8443 ? "https" : "http"}://${host}:${p.public}/`;
}

/** Shortens a home folder to ~. */
export const shortDir = (dir: string): string => dir.replace(/^(\/home\/[^/]+|\/Users\/[^/]+|\/root)(?=\/|$)/, "~");

export const shortImage = (image: string): string => image.replace(/@sha256:.*/, "").replace(/^sha256:(.{12}).*/, "$1");

const quote = (s: string): string => (/^[\w@%+=:,./\\~-]+$/.test(s) ? s : `'${s.replace(/'/g, `'\\''`)}'`);

/** The command that creates one service of a project, for a terminal. */
export function upCommand(p: Project, service: string): string {
  const usual = /[\\/](docker-)?compose(\.override)?\.ya?ml$/;
  const own = p.configFiles.every((f) => usual.test(f) && f.replace(/[\\/][^\\/]+$/, "") === p.dir);
  const files = own ? "" : p.configFiles.map((f) => ` -f ${quote(f)}`).join("");
  return `cd ${quote(p.dir)}\ndocker compose -p ${quote(p.name)}${files} up -d ${quote(service)}`;
}
