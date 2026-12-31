// Calls into the Go side (internal/appservice.Service) and its events.
// In the app this goes through Wails bindings. In a browser (`merry ui` and
// `merry-dev ui`, internal/devui) it goes over HTTP; that page is opened with
// ?token=..., which is kept for the session so that links between pages work.

import { t } from "./i18n";

const SERVICE = "github.com/tricknotes/merry-desktop/internal/appservice.Service";
const TOKEN_KEY = "merry-dev-token";

function devToken(): string | null {
  const fromURL = new URLSearchParams(location.search).get("token");
  try {
    if (fromURL) sessionStorage.setItem(TOKEN_KEY, fromURL);
    return fromURL ?? sessionStorage.getItem(TOKEN_KEY);
  } catch {
    return fromURL;
  }
}

const token = devToken();

/** True in a browser, false in the app. */
export const isDevUI = token !== null;

type Listener = (data: unknown) => void;
const listeners = new Map<string, Listener[]>();
let events: EventSource | null = null;

export async function call<T = unknown>(method: string, ...args: unknown[]): Promise<T> {
  if (!isDevUI) {
    const { Call } = await import("@wailsio/runtime");
    return (await Call.ByName(`${SERVICE}.${method}`, ...args)) as T;
  }
  const res = await fetch(`/api/call/${method}`, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Merry-Token": token! },
    body: JSON.stringify(args),
  });
  if (!res.ok) throw new Error((await res.text()).trim());
  return (await res.json()) as T;
}

/** Calls listener for each event; the result stops it. */
export function on(name: string, listener: Listener): () => void {
  if (!isDevUI) {
    const off = import("@wailsio/runtime").then(({ Events }) => Events.On(name, (e) => listener(e.data)));
    return () => void off.then((f) => f());
  }
  listeners.set(name, [...(listeners.get(name) ?? []), listener]);
  if (!events) {
    events = new EventSource(`/api/events?token=${encodeURIComponent(token!)}`);
    events.onmessage = (message) => {
      const { name: event, data } = JSON.parse(message.data) as { name: string; data: unknown };
      for (const l of listeners.get(event) ?? []) l(data);
    };
  }
  return () => {
    listeners.set(name, (listeners.get(name) ?? []).filter((l) => l !== listener));
  };
}

/** Shows links between the pages, unless the page has a window of its own. */
export function showDevNav(): void {
  if (new URLSearchParams(location.search).has("window")) return;
  const nav = document.createElement("nav");
  nav.className = "dev-nav";
  nav.innerHTML = `<a href="/">${t("← 戻る", "← Back")}</a> | <a href="/settings.html">${t("VM の設定", "VM settings")}</a> | <a href="/setup.html">${t("セットアップ", "Setup")}</a>`;
  document.body.prepend(nav);
}

/** Shows notices from the VM (for example a slow bind mount) at the top of the page. */
export function showNotices(): void {
  on("vm:notice", (data) => {
    const box = document.createElement("p");
    box.className = "notice";
    box.textContent = String(data);
    box.addEventListener("click", () => box.remove());
    box.title = t("クリックで閉じる", "Click to close");
    document.querySelector("main")?.prepend(box);
  });
}

/** Opens a page in the user's browser. */
export function openURL(url: string): void {
  if (isDevUI) {
    window.open(url, "_blank", "noopener");
    return;
  }
  void import("@wailsio/runtime").then(({ Browser }) => Browser.OpenURL(url));
}
