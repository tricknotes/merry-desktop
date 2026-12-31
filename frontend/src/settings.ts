import { t } from "./i18n";
import { bridge } from "./bridge";
import { showDevNav, showNotices } from "./native";
import { initBuildProxy } from "./buildproxy";
import { initIntegrations } from "./integrations";
import { initRegistries } from "./registry";
import { initUsage } from "./usage";
import { initScan } from "./scan";
import { initCleanup } from "./cleanup";
import { initContainerCA } from "./containerca";
import { initIdleStop } from "./idlestop";
import { initVolumes } from "./volumes";
import type { Resources, Snapshot, VmStatus } from "./types";
import "./style.css";
import "./chart.css";

const STATUS_LABELS: Record<VmStatus, string> = {
  stopped: t("停止中", "Stopped"),
  starting: t("起動中", "Starting"),
  running: t("稼働中", "Running"),
  error: t("異常", "Error"),
};

const statusEl = document.querySelector<HTMLSpanElement>("#status")!;
const detailEl = document.querySelector<HTMLParagraphElement>("#status-detail")!;
const form = document.querySelector<HTMLFormElement>("#settings")!;
const cpusEl = document.querySelector<HTMLInputElement>("#cpus")!;
const memoryEl = document.querySelector<HTMLInputElement>("#memory")!;
const diskEl = document.querySelector<HTMLInputElement>("#disk")!;
const messageEl = document.querySelector<HTMLParagraphElement>("#message")!;
const startEl = document.querySelector<HTMLButtonElement>("#start")!;
const stopEl = document.querySelector<HTMLButtonElement>("#stop")!;
const restartEl = document.querySelector<HTMLButtonElement>("#restart")!;

function show(snapshot: Snapshot): void {
  statusEl.dataset.status = snapshot.status;
  statusEl.textContent =
    snapshot.status === "running" && snapshot.sleeping ? t("休止中(docker コマンドで再開)", "Sleeping (any docker command wakes it)") : STATUS_LABELS[snapshot.status];
  detailEl.textContent = snapshot.message;
  // Same rules as the tray menu.
  const s = snapshot.status;
  startEl.disabled = !(s === "stopped" || s === "error");
  stopEl.disabled = !(s === "running" || s === "error");
  restartEl.disabled = !(s === "running" || s === "error");
}

for (const [el, op] of [
  [startEl, bridge.start],
  [stopEl, bridge.stop],
  [restartEl, bridge.restart],
] as const) {
  el.addEventListener("click", () => {
    detailEl.textContent = "";
    op().catch((error) => (detailEl.textContent = String(error)));
  });
}

for (const el of [cpusEl, memoryEl, diskEl]) el.placeholder = t("既定", "default");

/** An empty field means "default", sent as 0. */
const valueOf = (el: HTMLInputElement): number => (el.value.trim() === "" ? 0 : Number(el.value));
const fieldOf = (n: number): string => (n > 0 ? String(n) : "");

function fill(r: Resources): void {
  cpusEl.value = fieldOf(r.cpus);
  memoryEl.value = fieldOf(r.memoryMiB);
  diskEl.value = fieldOf(r.diskGiB);
}

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  messageEl.textContent = "";
  const resources: Resources = {
    cpus: valueOf(cpusEl),
    memoryMiB: valueOf(memoryEl),
    diskGiB: valueOf(diskEl),
  };
  try {
    const plan = await bridge.planResources(resources);
    let restartNow = false;
    if (plan.restartHost) {
      const ok = window.confirm(
        t(
          "CPU数とメモリは WSL 全体の設定(.wslconfig)です。ほかの WSL ディストリにも反映されます。\n元の .wslconfig はバックアップしてから書き換えます。保存しますか?",
          "CPUs and memory are settings of WSL as a whole (.wslconfig). They also apply to your other WSL distros.\nThe current .wslconfig is backed up before it is changed. Save?",
        ),
      );
      if (!ok) return;
      restartNow = window.confirm(
        t(
          "反映するには WSL 全体を再起動します。ほかの WSL ディストリも停止します。\n今すぐ再起動しますか?(キャンセルすると、次に WSL が起動したときに反映されます)",
          "To apply this, WSL as a whole has to restart. Your other WSL distros stop too.\nRestart now? (If you cancel, it applies the next time WSL starts.)",
        ),
      );
    } else if (plan.restartVM) {
      restartNow = window.confirm(
        t(
          "ディスク上限は VM の再起動で反映されます。今すぐ再起動しますか?\n(キャンセルすると、次の起動時に反映されます)",
          "The disk limit applies after the VM restarts. Restart now?\n(If you cancel, it applies at the next start.)",
        ),
      );
    }
    await bridge.applyResources(resources, restartNow);
    messageEl.textContent = restartNow ? t("保存して再起動しました", "Saved and restarted") : t("保存しました", "Saved");
  } catch (error) {
    messageEl.textContent = `${t("保存できませんでした", "Could not save")}: ${String(error)}`;
  }
});

async function init(): Promise<void> {
  document.title = `Merry Desktop - ${t("VM の設定", "VM settings")}`;
  showDevNav();
  showNotices();
  bridge.onChange(show);
  const snapshot = await bridge.getSnapshot();
  show(snapshot);
  fill(snapshot.resources);
  initUsage();
  initScan();
  await Promise.all([initRegistries(), initIntegrations(), initBuildProxy(), initCleanup(), initContainerCA(), initIdleStop(), initVolumes()]);
}

void init();
