// Small parts used on several pages.
import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { t } from "../i18n";
import type { Folder, Health, Port, Project } from "./api";
import { HEALTH_LABEL, UNCHECKED_LABEL, portURL, publicPorts, shortDir } from "./format";
import { openURL } from "../native";

const GLYPH: Record<Health, string> = {
  ok: "M4.5 8.2 7 10.7 11.5 5.6",
  done: "M4.5 8.2 7 10.7 11.5 5.6",
  failed: "M5.2 5.2 10.8 10.8 M10.8 5.2 5.2 10.8",
  warning: "M8 4.4V8.6 M8 11.2V11.4",
  starting: "M8 4.6V8.2L10.4 9.6",
  stopped: "M5.5 8H10.5",
};

/** The state as a mark: the shape says it too, not only the color. */
export function StateMark({ health, size = 16 }: { health: Health; size?: number }) {
  return (
    <svg class={`mark ${health}`} width={size} height={size} viewBox="0 0 16 16" role="img" aria-label={HEALTH_LABEL[health]}>
      <circle cx="8" cy="8" r="7.5" />
      <path d={GLYPH[health]} />
    </svg>
  );
}

export function State({ health, unchecked }: { health: Health; unchecked?: boolean }) {
  return (
    <span class={`state ${health}`}>
      <StateMark health={health} />
      {unchecked && health === "ok" ? UNCHECKED_LABEL : HEALTH_LABEL[health]}
    </span>
  );
}

export function Ports({ ports }: { ports: Port[] }) {
  return (
    <>
      {publicPorts(ports).map((p) =>
        p.proto === "tcp" ? (
          <a
            class="port"
            href={portURL(p)}
            title={t(`${portURL(p)} を開く(コンテナのポート ${p.private})`, `Open ${portURL(p)} (port ${p.private} of the container)`)}
            onClick={(e) => {
              e.preventDefault();
              e.stopPropagation();
              openURL(portURL(p));
            }}
          >
            :{p.public}
          </a>
        ) : (
          <span class="port">
            :{p.public}/{p.proto}
          </span>
        ),
      )}
    </>
  );
}

export function FolderLine({ project }: { project: Project }) {
  const f: Folder = project.folder;
  if (!project.dir) return <span class="muted">{t("フォルダは分かりません", "Folder not known")}</span>;
  return (
    <span class="folder" title={project.dir}>
      <span class={f.state === "missing" ? "dir gone" : "dir"}>{shortDir(project.dir)}</span>
      {f.state === "missing" && <span class="tag bad">{t("フォルダなし", "folder is gone")}</span>}
      {f.worktree && <span class="tag">worktree</span>}
      {f.branch && <span class="tag branch">{f.branch}</span>}
    </span>
  );
}

export function Spinner({ children }: { children?: ComponentChildren }) {
  return (
    <p class="loading" role="status">
      <span class="spinner" aria-hidden="true" />
      {children}
    </p>
  );
}

export function Empty({ title, children }: { title: string; children?: ComponentChildren }) {
  return (
    <div class="empty">
      <h2>{title}</h2>
      {children}
    </div>
  );
}

export function Dialog(props: { title: string; onClose: () => void; locked?: boolean; children: ComponentChildren }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    ref.current?.showModal();
  }, []);
  return (
    <dialog
      ref={ref}
      aria-label={props.title}
      onCancel={(e) => {
        e.preventDefault();
        if (!props.locked) props.onClose();
      }}
    >
      <h2>{props.title}</h2>
      {props.children}
    </dialog>
  );
}

/** A checkbox that can show "some". */
export function Check(props: { label: string; checked: boolean; some?: boolean; disabled?: boolean; onChange: (on: boolean) => void }) {
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (ref.current) ref.current.indeterminate = !!props.some && !props.checked;
  }, [props.some, props.checked]);
  return (
    <input
      ref={ref}
      type="checkbox"
      aria-label={props.label}
      checked={props.checked}
      disabled={props.disabled}
      onClick={(e) => e.stopPropagation()}
      onChange={(e) => props.onChange(e.currentTarget.checked)}
    />
  );
}

/** Runs one operation at a time and keeps its error. */
export function useBusy(): [boolean, string, (f: () => Promise<unknown>) => Promise<void>, () => void] {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const run = async (f: () => Promise<unknown>) => {
    setBusy(true);
    setError("");
    try {
      await f();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  };
  return [busy, error, run, () => setError("")];
}

/** The text of an error; Wails wraps the message of the Go side in JSON. */
export function message(e: unknown): string {
  const text = e instanceof Error ? e.message : String(e);
  try {
    const parsed = JSON.parse(text) as { message?: string };
    if (parsed.message) return parsed.message;
  } catch {
    // not JSON
  }
  return text;
}
