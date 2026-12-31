// A shell in a container (F-43).
import "@xterm/xterm/css/xterm.css";
import { useEffect, useRef, useState } from "preact/hooks";
import { t } from "../i18n";
import { api, type Container } from "./api";
import { message } from "./ui";

const encode = (bytes: Uint8Array): string => btoa(Array.from(bytes, (b) => String.fromCharCode(b)).join(""));
const decode = (text: string): Uint8Array => Uint8Array.from(atob(text), (c) => c.charCodeAt(0));

/** Connects a terminal in box with a shell; the result ends both. */
function connect(box: HTMLElement, container: string, user: string, ended: (why: string) => void): () => void {
  let stopped = false;
  let id = "";
  let cleanup = (): void => {};
  const start = async () => {
    const [{ Terminal }, { FitAddon }] = await Promise.all([import("@xterm/xterm"), import("@xterm/addon-fit")]);
    if (stopped) return;
    const term = new Terminal({
      cursorBlink: true,
      fontSize: 13,
      fontFamily: 'ui-monospace, "Cascadia Mono", Menlo, Consolas, "Noto Sans Mono CJK JP", monospace',
      theme: { background: "#14171d", foreground: "#e6e9ef", cursor: "#e6e9ef" },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(box);
    fit.fit();
    term.focus();

    // Key strokes go out one request after the other, so that they keep their order.
    let waiting: number[] = [];
    let sending = false;
    const flush = async () => {
      if (sending || !id) return;
      sending = true;
      try {
        while (waiting.length > 0 && !stopped) {
          const part = waiting.slice(0, 200_000);
          waiting = waiting.slice(part.length);
          await api.writeShell(id, encode(Uint8Array.from(part)));
        }
      } catch {
        waiting = []; // the reader says that the shell ended
      }
      sending = false;
    };
    const type = (bytes: Uint8Array) => {
      for (const b of bytes) waiting.push(b);
      void flush();
    };
    term.onData((text) => type(new TextEncoder().encode(text)));
    term.onBinary((text) => type(Uint8Array.from(text, (c) => c.charCodeAt(0))));
    let resizing = 0;
    term.onResize(({ cols, rows }) => {
      clearTimeout(resizing);
      resizing = window.setTimeout(() => id && !stopped && void api.resizeShell(id, cols, rows).catch(() => {}), 100);
    });
    const watch = new ResizeObserver(() => fit.fit());
    watch.observe(box);
    cleanup = () => {
      clearTimeout(resizing);
      watch.disconnect();
      term.dispose();
    };

    const opened = await api.openShell(container, user, term.cols, term.rows);
    if (stopped) {
      void api.closeShell(opened);
      return;
    }
    id = opened;
    void flush();
    for (;;) {
      const out = await api.readShell(id);
      if (stopped) return;
      // Wait until it is shown: a program can write faster than that.
      await new Promise<void>((shown) => term.write(decode(out.data), shown));
      if (!out.ended) continue;
      id = "";
      term.options.disableStdin = true;
      term.options.cursorBlink = false;
      return ended(out.error || (out.exitCode === -1 ? t("コンテナが止まりました", "The container stopped") : out.exitCode === 0 ? t("シェルが終わりました", "The shell has ended") : t(`シェルが終わりました(終了コード ${out.exitCode})`, `The shell has ended (exit code ${out.exitCode})`)));
    }
  };
  start().catch((e: unknown) => {
    if (!stopped) ended(message(e));
  });
  return () => {
    stopped = true;
    if (id) void api.closeShell(id).catch(() => {});
    cleanup();
  };
}

/** A shell in one of the containers, at the bottom of the page. */
export function Shell({ title, containers, onClose }: { title: string; containers: Container[]; onClose: () => void }) {
  const box = useRef<HTMLDivElement>(null);
  const running = containers.filter((c) => c.state === "running");
  const [picked, setPicked] = useState(running[0]?.id ?? "");
  const [root, setRoot] = useState(false);
  const [round, setRound] = useState(0);
  const [over, setOver] = useState("");
  useEffect(() => {
    setOver("");
    if (!picked || !box.current) return;
    return connect(box.current, picked, root ? "0" : "", setOver);
  }, [picked, root, round]);
  const again = () => {
    // The container may have been replaced since.
    setPicked(running.find((c) => c.id === picked)?.id ?? running[0]?.id ?? "");
    setRound(round + 1);
  };
  return (
    <section class="drawer shell" aria-label={t(`${title} のシェル`, `Shell in ${title}`)}>
      <header>
        <h2>{t(`${title} のシェル`, `Shell in ${title}`)}</h2>
        <span class="actions">
          {running.length > 1 && (
            <select aria-label={t("コンテナ", "Container")} value={picked} onChange={(e) => setPicked(e.currentTarget.value)}>
              {running.map((c) => (
                <option value={c.id}>{c.name}</option>
              ))}
            </select>
          )}
          <label title={t("イメージで決めたユーザーの代わりに、root でシェルを開き直します", "Opens the shell again as root instead of the user of the image")}>
            <input type="checkbox" checked={root} onChange={(e) => setRoot(e.currentTarget.checked)} /> {t("root で開く", "as root")}
          </label>
          <button type="button" class="close" aria-label={t("閉じる", "Close")} title={t("シェルを終わらせて閉じる", "End the shell and close")} onClick={onClose}>
            ×
          </button>
        </span>
      </header>
      {over && (
        <p class="note" role="status">
          {over}{" "}
          <button type="button" disabled={running.length === 0} onClick={again}>
            {t("開き直す", "Open again")}
          </button>
        </p>
      )}
      <div class="shell-box" ref={box} />
    </section>
  );
}
