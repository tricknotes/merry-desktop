import { count, t } from "../i18n";
import type { Health, Kind, Need, Port, Project } from "./api";

export const HEALTH_LABEL: Record<Health, string> = {
  ok: t("正常", "OK"),
  starting: t("準備中", "Starting"),
  warning: t("注意", "Warning"),
  failed: t("異常", "Failed"),
  done: t("完了", "Done"),
  stopped: t("停止", "Stopped"),
};

/** Of a container that runs, when nothing tells about the program inside. */
export const UNCHECKED_LABEL = t("動作中(healthcheck なし)", "Running (no healthcheck)");

export const KIND_LABEL: Record<Kind, string> = {
  container: t("コンテナ", "Container"),
  volume: t("ボリューム", "Volume"),
  network: t("ネットワーク", "Network"),
  image: t("イメージ", "Image"),
  buildCache: t("ビルドキャッシュ", "Build cache"),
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

const past = (n: number, unit: string): string => t(`${n} ${unit}前`, `${count(n, unit)} ago`);

export function ago(time: string, now = Date.now()): string {
  if (!known(time)) return "";
  const s = Math.max(0, (now - new Date(time).getTime()) / 1000);
  if (s < 60) return t("たった今", "just now");
  if (s < 3600) return past(Math.floor(s / 60), t("分", "minute"));
  if (s < 86400) return past(Math.floor(s / 3600), t("時間", "hour"));
  return past(Math.floor(s / 86400), t("日", "day"));
}

export function duration(seconds: number): string {
  if (seconds < 60) return t(`${seconds.toFixed(1)} 秒`, `${seconds.toFixed(1)} s`);
  const [m, s] = [Math.floor(seconds / 60), Math.floor(seconds % 60)];
  return t(`${m} 分 ${s} 秒`, `${m} min ${s} s`);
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
