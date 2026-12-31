import { setLang, type Lang } from "./i18n";
import { call, on } from "./native";

/**
 * Asks for the language, keeps the texts of the HTML that are in it, and then
 * loads the page. The modules of the page hold texts, so none may be loaded
 * earlier. Another language loads the page again.
 */
export async function boot(page: () => Promise<unknown>): Promise<void> {
  let lang: Lang = "en";
  try {
    lang = (await call<{ current: Lang }>("Language")).current;
  } catch {
    // The page itself shows what is wrong with the connection.
  }
  setLang(lang);
  for (const el of document.querySelectorAll<HTMLElement>("body [lang]")) {
    if (el.lang === lang) el.removeAttribute("lang");
    else el.remove();
  }
  on("language:changed", () => location.reload());
  await page();
  document.body.hidden = false;
}
