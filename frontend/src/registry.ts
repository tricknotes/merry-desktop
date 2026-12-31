import { t } from "./i18n";
import { call } from "./native";

const listEl = document.querySelector<HTMLUListElement>("#registries")!;
const addForm = document.querySelector<HTMLFormElement>("#add-registry")!;
const registryEl = document.querySelector<HTMLInputElement>("#registry")!;
const loginForm = document.querySelector<HTMLFormElement>("#login")!;
const loginServerEl = document.querySelector<HTMLElement>("#login-server")!;
const usernameEl = document.querySelector<HTMLInputElement>("#username")!;
const passwordEl = document.querySelector<HTMLInputElement>("#password")!;
const messageEl = document.querySelector<HTMLParagraphElement>("#registry-message")!;

let selected = "";

function render(registries: string[]): void {
  listEl.replaceChildren(
    ...registries.map((server) => {
      const item = document.createElement("li");
      const name = document.createElement("span");
      name.textContent = server;
      const login = document.createElement("button");
      login.type = "button";
      login.textContent = t("ログイン", "Log in");
      login.addEventListener("click", () => {
        selected = server;
        loginServerEl.textContent = server;
        loginForm.hidden = false;
        messageEl.textContent = "";
        usernameEl.focus();
      });
      const remove = document.createElement("button");
      remove.type = "button";
      remove.textContent = t("削除", "Remove");
      remove.addEventListener("click", async () => {
        render(await call<string[]>("RemoveRegistry", server));
      });
      item.append(name, login, remove);
      return item;
    }),
  );
}

addForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  messageEl.textContent = "";
  try {
    render(await call<string[]>("AddRegistry", registryEl.value));
    registryEl.value = "";
  } catch (error) {
    messageEl.textContent = String(error);
  }
});

loginForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  messageEl.textContent = t("ログインしています…", "Logging in…");
  try {
    await call("Login", selected, usernameEl.value, passwordEl.value);
    messageEl.textContent = t(`${selected} にログインしました`, `Logged in to ${selected}`);
    loginForm.hidden = true;
  } catch (error) {
    messageEl.textContent = `${t("ログインできませんでした", "Could not log in")}: ${String(error)}`;
  } finally {
    // Never keep the password around in the page.
    passwordEl.value = "";
  }
});

export async function initRegistries(): Promise<void> {
  render((await call<string[] | null>("Registries")) ?? []);
}
