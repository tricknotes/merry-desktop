// Where the environment variables of a project get their values (F-38).
import { useEffect, useState } from "preact/hooks";
import { api, type EnvState, type EnvView, type Project } from "./api";
import { Spinner, message, useBusy } from "./ui";

const LABEL: Record<EnvState, string> = {
  set: "環境変数か .env にあります",
  default: "Compose ファイルの既定値を使います",
  command: "コマンドで取り出します",
  with: "まとめて渡すコマンドから受け取ります",
  optional: "なくてもよい",
  missing: "値がありません",
  unused: "作っていないサービスだけが使います",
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
  if (!view) return <Spinner>Compose ファイルを読んでいます</Spinner>;
  if (view.variables.length === 0) return <p class="muted">Compose ファイルは環境変数を使っていません。</p>;
  const missing = view.variables.filter((v) => v.state === "missing");
  const up = () => {
    setDone("");
    return run(async () => {
      await api.upProject(project.name);
      setDone("起動しました。");
    });
  };
  return (
    <div class="env">
      <p>
        値を出すコマンドを決めておくと、起動のたびに取り出して docker compose に渡します。保存するのはコマンドだけで、値は保存も表示もしません。
        {project.folder.repo && " 同じリポジトリの worktree で共通です。"}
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
              <th>変数</th>
              <th>値</th>
              <th>値を出すコマンド</th>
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
          この設定で起動
        </button>
        {busy && <Spinner>起動しています。ビルドがあると、時間がかかります</Spinner>}
        {!busy && done && <span role="status">{done}</span>}
      </div>
      <p class="muted">
        {missing.length > 0
          ? "値のない変数があるので、起動できません。コマンドを決めるか、「なくてもよい」にしてください。"
          : "docker compose up を実行します。設定が変わったコンテナは作り直します。ボリュームのデータは残ります。"}
      </p>
      <p class="muted">
        パスフレーズをターミナルで入力する設定のときは、画面からは取り出せません。プロジェクトのフォルダで <code>merry up</code> を実行してください。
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
        まとめて渡すコマンド(使うときだけ)
        <input value={text} placeholder="op run --env-file=.env.tpl --" spellcheck={false} disabled={busy} onInput={(e) => setText(e.currentTarget.value)} />
      </label>
      <button type="submit" disabled={busy || text.trim() === view.with}>
        保存
      </button>
      {!view.with &&
        view.withSuggestions.map((s) => (
          <button type="button" class="link" disabled={busy} onClick={() => save(s)}>
            {s} を使う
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
        setSaid({ ok: r.ok, text: r.unknown || r.ok ? r.message : `保存しましたが、${r.message}` });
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
        <small>{v.services.join("、")}</small>
      </td>
      <td class={v.state === "missing" && !v.later ? "bad" : undefined}>
        {LABEL[v.state]}
        {v.later && (
          <>
            <br />
            <small>{v.buildOnly ? "ビルドにだけ使います。いまのコンテナには影響しません" : "いまのコンテナには渡っています。作り直すときに要ります"}</small>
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
            aria-label={`${v.name} の値を出すコマンド`}
            value={text}
            list="env-commands"
            placeholder="pass show …、op read op://… など"
            spellcheck={false}
            autocomplete="off"
            disabled={busy}
            onInput={(e) => setText(e.currentTarget.value)}
          />
          <button type="submit" disabled={busy || text.trim() === v.command}>
            {busy ? "確認中" : "保存"}
          </button>
          {!v.required && (v.state === "missing" || v.state === "optional") && (
            <label class="optional">
              <input type="checkbox" checked={v.state === "optional"} disabled={busy} onChange={(e) => save({ optional: e.currentTarget.checked })} />
              なくてもよい
            </label>
          )}
        </form>
        {v.state === "missing" &&
          v.suggestions.map((s) => (
            <button type="button" class="link" disabled={busy} onClick={() => save({ command: s })}>
              {s} を使う
            </button>
          ))}
        {(error || said.text) && <pre class={error || !said.ok ? "error" : "muted"}>{error || said.text}</pre>}
      </td>
    </tr>
  );
}
