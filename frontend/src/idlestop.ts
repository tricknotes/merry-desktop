import { count, t } from "./i18n";
import { call } from "./native";

const select = document.querySelector<HTMLSelectElement>("#idle-stop")!;
const messageEl = document.querySelector<HTMLParagraphElement>("#idle-stop-message")!;

select.addEventListener("change", async () => {
  const minutes = Number(select.value);
  select.disabled = true;
  messageEl.textContent = "";
  try {
    await call("SetIdleStopMinutes", minutes);
    messageEl.textContent = minutes > 0 ? t(`${minutes} 分で休止します。`, `Sleeps after ${count(minutes, "minute")}.`) : t("休止しません。", "Never sleeps.");
  } catch (error) {
    messageEl.textContent = String(error);
    select.value = String(await call<number>("IdleStopMinutes"));
  } finally {
    select.disabled = false;
  }
});

export async function initIdleStop(): Promise<void> {
  const minutes = await call<number>("IdleStopMinutes");
  if (![...select.options].some((o) => Number(o.value) === minutes)) {
    select.add(new Option("", String(minutes)));
  }
  for (const o of select.options) {
    o.text = o.value === "0" ? t("止めない", "Never") : t(`${o.value} 分`, count(Number(o.value), "minute"));
  }
  select.value = String(minutes);
}
