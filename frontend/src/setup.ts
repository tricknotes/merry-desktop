import { t } from "./i18n";
import { call, on, showDevNav } from "./native";
import "./style.css";

type SetupState = "running" | "done" | "skipped" | "failed";

interface SetupEvent {
  step: string;
  state: SetupState;
  message: string;
}

const MARKS: Record<SetupState, string> = {
  running: "…",
  done: "✓",
  skipped: "–",
  failed: "✗",
};

const runButton = document.querySelector<HTMLButtonElement>("#run")!;
const resultEl = document.querySelector<HTMLParagraphElement>("#result")!;

function show(event: SetupEvent): void {
  const item = document.querySelector<HTMLLIElement>(`li[data-step="${event.step}"]`);
  if (!item) return;
  item.dataset.state = event.state;
  item.querySelector(".mark")!.textContent = MARKS[event.state];
  item.querySelector(".detail")!.textContent = event.message;
}

function reset(): void {
  document.querySelectorAll<HTMLLIElement>("li[data-step]").forEach((item) => {
    delete item.dataset.state;
    item.querySelector(".mark")!.textContent = "";
    item.querySelector(".detail")!.textContent = "";
  });
}

document.title = `Merry Desktop - ${t("セットアップ", "Setup")}`;
showDevNav();
on("setup:event", (data) => show(data as SetupEvent));

const recreateButton = document.querySelector<HTMLButtonElement>("#recreate")!;

recreateButton.addEventListener("click", async () => {
  const first = window.confirm(
    t(
      "VM を削除して、最初から作り直します。\nVM の中のイメージ、コンテナ、ボリュームはすべて消え、元に戻せません。続けますか?",
      "This deletes the VM and creates it from scratch.\nAll images, containers and volumes in the VM are lost and cannot be recovered. Continue?",
    ),
  );
  if (!first) return;
  const second = window.confirm(t("本当に作り直しますか? 必要なデータは先に退避してください。", "Really create it again? Save the data you need first."));
  if (!second) return;
  runButton.disabled = recreateButton.disabled = true;
  resultEl.textContent = "";
  reset();
  try {
    await call("RecreateVM");
    resultEl.textContent = t("VM を作り直しました。", "The VM was created again.");
  } catch (error) {
    resultEl.textContent = t("作り直しが途中で止まりました。表示された内容を確認して、「開始」でセットアップをやり直してください。", "It stopped before it was done. Read what is shown above, and run the setup again with Start.");
    console.error(error);
  } finally {
    runButton.disabled = recreateButton.disabled = false;
  }
});

runButton.addEventListener("click", async () => {
  runButton.disabled = true;
  resultEl.textContent = "";
  reset();
  try {
    await call("RunSetup");
    resultEl.textContent = t("セットアップが完了しました。ターミナルから docker を使えます。", "The setup is done. You can use docker in a terminal.");
    runButton.textContent = t("もう一度実行", "Run again");
  } catch (error) {
    resultEl.textContent = t("セットアップが途中で止まりました。表示された内容を確認して、もう一度実行してください。", "The setup stopped before it was done. Read what is shown above, and run it again.");
    runButton.textContent = t("もう一度実行", "Run again");
    console.error(error);
  } finally {
    runButton.disabled = false;
  }
});
