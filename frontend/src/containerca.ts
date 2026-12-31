import { t } from "./i18n";
import { call } from "./native";

const box = document.querySelector<HTMLInputElement>("#container-ca")!;
const messageEl = document.querySelector<HTMLParagraphElement>("#container-ca-message")!;

box.addEventListener("change", async () => {
  const enable = box.checked;
  box.disabled = true;
  messageEl.textContent = "";
  try {
    await call("SetContainerCA", enable);
    messageEl.textContent = enable
      ? t("オンにしました。これから作るコンテナに反映されます。", "Turned on. It applies to containers created from now on.")
      : t("オフにしました。これから作るコンテナには渡しません。", "Turned off. Containers created from now on do not get it.");
  } catch (error) {
    box.checked = !enable;
    messageEl.textContent = String(error);
  } finally {
    box.disabled = false;
  }
});

export async function initContainerCA(): Promise<void> {
  box.checked = await call<boolean>("ContainerCAEnabled");
}
