// Where the environment variables of a project get their values (F-38).
import { useEffect, useState } from "preact/hooks";
import { list, t } from "../i18n";
import { api, type EnvState, type EnvView, type Project } from "./api";
import { Spinner, message, useBusy } from "./ui";

const LABEL: Record<EnvState, string> = {
  set: t("環境変数か .env にあります", "set in the environment or .env"),
  default: t("Compose ファイルの既定値を使います", "uses the default in the Compose file"),
  command: t("コマンドで取り出します", "comes from the command"),
  with: t("まとめて渡すコマンドから受け取ります", "comes from the command that passes them all"),
  optional: t("なくてもよい", "optional"),
  missing: t("値がありません", "no value"),
  unused: t("作っていないサービスだけが使います", "only used by services that are not created"),
};

export interface EnvData {
  view?: EnvView;
  error: string;
  reload: () => Promise<void>;
}

/** Reads the variables when the page of a project opens. */
export function useEnv(project: string, ready: boolean): EnvData {
  const [data, setData] = useState<{ project: string; view?: EnvView; error: string }>({ project, error: "" });
  const read = async (stopped = () => false) => {
    try {
      const view = await api.projectEnv(project);
      if (!stopped()) setData({ project, view, error: "" });
    } catch (e) {
      if (!stopped()) setData({ project, error: message(e) });
    }
  };
  useEffect(() => {
    let stopped = false;
    if (ready) void read(() => stopped);
    return () => {
      stopped = true;
    };
  }, [project, ready]);
  const own = data.project === project;
  return { view: own ? data.view : undefined, error: own ? data.error : "", reload: () => read() };
}

export function Env({ project, env }: { project: Project; env: EnvData }) {
  const { view, error, reload } = env;
  const [busy, failed, run] = useBusy();
  const [done, setDone] = useState("");
  if (error) return <p class="error">{error}</p>;
  if (!view) return <Spinner>{t("Compose ファイルを読んでいます", "Reading the Compose files")}</Spinner>;
  if (view.variables.length === 0) return <p class="muted">{t("Compose ファイルは環境変数を使っていません。", "The Compose files use no environment variables.")}</p>;
  const missing = view.variables.filter((v) => v.state === "missing");
  const up = () => {
    setDone("");
    return run(async () => {
      await api.upProject(project.name);
      setDone(t("起動しました。", "Started."));
    });
  };
  return (
    <div class="env">
      <p>
        {t("値を出すコマンドを決めておくと、起動のたびに取り出して docker compose に渡します。保存するのはコマンドだけで、値は保存も表示もしません。", "Choose commands that print the values, and each start gets them and passes them to docker compose. Only the commands are stored; the values are neither stored nor shown.")}
        {project.folder.repo && t(" 同じリポジトリの worktree で共通です。", " Worktrees of the same repository share this.")}
      </p>
      <With key={view.with} project={project.name} view={view} reload={reload} />
      <datalist id="env-commands">
        {view.commands.map((c) => (
          <option value={c} />
        ))}
      </datalist>
      <div class="scroll">
        <table class="list">
          <thead>
            <tr>
              <th>{t("変数", "Variable")}</th>
              <th>{t("値", "Value")}</th>
              <th>{t("値を出すコマンド", "Command that prints the value")}</th>
            </tr>
          </thead>
          <tbody>
            {view.variables.map((v) => (
              <Row key={v.name} project={project.name} v={v} reload={reload} />
            ))}
          </tbody>
        </table>
      </div>
      {failed && (
        <pre class="error" role="alert">
          {failed}
        </pre>
      )}
      <div class="actions">
        <button type="button" class="primary" disabled={busy || missing.length > 0} onClick={up}>
          {t("この設定で起動", "Start with these settings")}
        </button>
        {busy && <Spinner>{t("起動しています。ビルドがあると、時間がかかります", "Starting. This takes a while if there is something to build")}</Spinner>}
        {!busy && done && <span role="status">{done}</span>}
      </div>
      <p class="muted">
        {missing.length > 0
          ? t("値のない変数があるので、起動できません。コマンドを決めるか、「なくてもよい」にしてください。", "It cannot start, because some variables have no value. Choose a command, or mark them as optional.")
          : t("docker compose up を実行します。設定が変わったコンテナは作り直します。ボリュームのデータは残ります。", "Runs docker compose up. Containers whose settings changed are created again. The data in volumes stays.")}
      </p>
      <p class="muted">
        {t(
          <>
            パスフレーズをターミナルで入力する設定のときは、画面からは取り出せません。プロジェクトのフォルダで <code>merry up</code> を実行してください。
          </>,
          <>
            If a passphrase has to be typed in a terminal, the values cannot be read from here. Run <code>merry up</code> in the folder of the project instead.
          </>,
        )}
      </p>
    </div>
  );
}

function With({ project, view, reload }: { project: string; view: EnvView; reload: () => Promise<void> }) {
  const [text, setText] = useState(view.with);
  const [busy, error, run] = useBusy();
  const save = (command: string) =>
    run(async () => {
      await api.setEnvWith(project, command);
      await reload();
    });
  return (
    <form
      class="with"
      onSubmit={(e) => {
        e.preventDefault();
        void save(text);
      }}
    >
      <label>
        {t("まとめて渡すコマンド(使うときだけ)", "Command that passes them all (if you use one)")}
        <input value={text} placeholder="op run --env-file=.env.tpl --" spellcheck={false} disabled={busy} onInput={(e) => setText(e.currentTarget.value)} />
      </label>
      <button type="submit" disabled={busy || text.trim() === view.with}>
        {t("保存", "Save")}
      </button>
      {!view.with &&
        view.withSuggestions.map((s) => (
          <button type="button" class="link" disabled={busy} onClick={() => save(s)}>
            {t(`${s} を使う`, `Use ${s}`)}
          </button>
        ))}
      {error && <p class="error">{error}</p>}
    </form>
  );
}

function Row({ project, v, reload }: { project: string; v: EnvView["variables"][number]; reload: () => Promise<void> }) {
  const [text, setText] = useState(v.command);
  const [said, setSaid] = useState({ ok: true, text: "" });
  const [busy, error, run] = useBusy();
  const save = (source: { command?: string; optional?: boolean }) =>
    run(async () => {
      setSaid({ ok: true, text: "" });
      const r = await api.setEnvSource(project, v.name, source);
      if (source.command) {
        setSaid({ ok: r.ok, text: r.unknown || r.ok ? r.message : t(`保存しましたが、${r.message}`, `Saved, but: ${r.message}`) });
      }
      if (!r.unknown) {
        setText(source.command ?? "");
        await reload();
      }
    });
  return (
    <tr>
      <td>
        <code>{v.name}</code>
        <br />
        <small>{list(v.services)}</small>
      </td>
      <td class={v.state === "missing" && !v.later ? "bad" : undefined}>
        {LABEL[v.state]}
        {v.later && (
          <>
            <br />
            <small>{v.buildOnly ? t("ビルドにだけ使います。いまのコンテナには影響しません", "Only used for builds. The current containers are not affected") : t("いまのコンテナには渡っています。作り直すときに要ります", "The current containers have it. It is needed when they are created again")}</small>
          </>
        )}
      </td>
      <td>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void save({ command: text.trim() });
          }}
        >
          <input
            aria-label={t(`${v.name} の値を出すコマンド`, `Command that prints the value of ${v.name}`)}
            value={text}
            list="env-commands"
            placeholder={t("pass show …、op read op://… など", "such as pass show …, op read op://…")}
            spellcheck={false}
            autocomplete="off"
            disabled={busy}
            onInput={(e) => setText(e.currentTarget.value)}
          />
          <button type="submit" disabled={busy || text.trim() === v.command}>
            {busy ? t("確認中", "Checking") : t("保存", "Save")}
          </button>
          {!v.required && (v.state === "missing" || v.state === "optional") && (
            <label class="optional">
              <input type="checkbox" checked={v.state === "optional"} disabled={busy} onChange={(e) => save({ optional: e.currentTarget.checked })} />
              {t("なくてもよい", "optional")}
            </label>
          )}
        </form>
        {v.state === "missing" &&
          v.suggestions.map((s) => (
            <button type="button" class="link" disabled={busy} onClick={() => save({ command: s })}>
              {t(`${s} を使う`, `Use ${s}`)}
            </button>
          ))}
        {(error || said.text) && <pre class={error || !said.ok ? "error" : "muted"}>{error || said.text}</pre>}
      </td>
    </tr>
  );
}
