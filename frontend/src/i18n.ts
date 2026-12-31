// The language of the page (F-47). Both texts stand next to each other in the
// code, as in internal/i18n.

export type Lang = "ja" | "en";

let lang: Lang = "en";

/** boot.ts calls this before it loads the rest of the page. */
export function setLang(l: Lang): void {
  lang = l;
  document.documentElement.lang = l;
}

/** The text (or the elements) of the current language. */
export const t = <A, B>(ja: A, en: B): A | B => (lang === "ja" ? ja : en);

export const list = (names: string[]): string => names.join(t("、", ", "));

/** "1 volume", "2 volumes" for the English texts. */
export const count = (n: number, noun: string): string => `${n} ${noun}${n === 1 ? "" : "s"}`;

/** A remark in parentheses behind a text. English has a space before them. */
export const paren = (s: string): string => t(`(${s})`, ` (${s})`);

/** For dates: how the user writes them, if that is in the current language. */
export function locale(): string {
  const own = navigator.languages.find((l) => l.split("-")[0] === lang);
  try {
    // A browser on Linux without a locale says "en-US@posix", which is not a valid one.
    return own ? Intl.getCanonicalLocales(own)[0] : lang;
  } catch {
    return lang;
  }
}
