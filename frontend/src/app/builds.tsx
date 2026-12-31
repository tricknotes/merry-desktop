// The build history of a project (F-46).
import { useEffect, useState } from "preact/hooks";
import { locale, t } from "../i18n";
import { api, type Build, type BuildStep, type Project } from "./api";
import { ago, duration } from "./format";
import { Empty, message, Spinner, StateMark } from "./ui";

const LABEL = { completed: t("成功", "Succeeded"), failed: t("失敗", "Failed"), running: t("実行中", "Running"), canceled: t("中止", "Canceled") } as const;
const MARK = { completed: "ok", failed: "failed", running: "starting", canceled: "stopped" } as const;

export function Builds({ project }: { project: Project }) {
  const [builds, setBuilds] = useState<Build[] | null>(null);
  const [error, setError] = useState("");
  const [picked, setPicked] = useState("");
  // Containers change after a build: look again.
  const key = project.services.flatMap((s) => s.containers.map((c) => c.id)).join();
  const running = builds?.some((b) => b.status === "running") ?? false;
  useEffect(() => {
    let stopped = false;
    let timer = 0;
    const read = async () => {
      try {
        const list = await api.builds(project.name);
        if (stopped) return;
        setBuilds(list);
        setError("");
      } catch (e) {
        if (!stopped) setError(message(e));
      }
      if (!stopped) timer = window.setTimeout(read, running ? 2000 : 10000);
    };
    void read();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [project.name, key, running]);

  if (error) return <p class="error">{error}</p>;
  if (!builds) return <Spinner>{t("履歴を読んでいます", "Reading the history")}</Spinner>;
  if (builds.length === 0)
    return (
      <Empty title={t("ビルドの履歴はありません", "There are no builds in the history")}>
        <p>{t("このプロジェクトのイメージをビルドすると、ここに出ます。エンジンが残している、最近のビルドだけです。", "When you build an image of this project, it shows up here. These are only the recent builds that the engine keeps.")}</p>
      </Empty>
    );
  // The newest one, unless the user picked another.
  const shown = builds.find((b) => b.ref === picked) ?? builds[0];
  return (
    <div class="builds">
      <div class="scroll">
        <table class="list">
          <thead>
            <tr>
              <th>{t("結果", "Result")}</th>
              <th>{t("サービス", "Service")}</th>
              <th>{t("日時", "When")}</th>
              <th class="num">{t("時間", "Time")}</th>
              <th class="num">{t("キャッシュ", "Cached")}</th>
              <th>{t("失敗したところ", "Failed at")}</th>
            </tr>
          </thead>
          <tbody>
            {builds.map((b) => (
              <tr key={b.ref} class={b === shown ? "picked" : undefined}>
                <td>
                  <button type="button" class="link" aria-pressed={b === shown} onClick={() => setPicked(b.ref)}>
                    <StateMark health={MARK[b.status] ?? "stopped"} /> {LABEL[b.status] ?? b.status}
                  </button>
                </td>
                <td>{b.service || b.name}</td>
                <td title={new Date(b.started).toLocaleString(locale())}>{ago(b.started)}</td>
                <td class="num">{b.status === "running" ? "" : duration(b.seconds)}</td>
                <td class="num">
                  {b.cached} / {b.steps}
                </td>
                <td>{b.failure && <code>{b.failure.line > 0 ? `${b.failure.file}:${b.failure.line}` : b.failure.message.slice(0, 80)}</code>}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <Details key={shown.ref} build={shown} />
    </div>
  );
}

function Details({ build: b }: { build: Build }) {
  const [steps, setSteps] = useState<BuildStep[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let stopped = false;
    if (b.status === "running") return;
    api.buildSteps(b.ref).then(
      (s) => !stopped && setSteps(s),
      (e) => !stopped && setError(message(e)),
    );
    return () => {
      stopped = true;
    };
  }, [b.ref, b.status]);
  const f = b.failure;
  const failed = steps?.find((s) => f && s.name === f.step);
  const longest = Math.max(0.001, ...(steps ?? []).map((s) => s.seconds));
  return (
    <section class="build" aria-label={t("選んだビルド", "The selected build")}>
      <h2>
        {t(`${b.service || b.name} のビルド`, `Build of ${b.service || b.name}`)} <small>{new Date(b.started).toLocaleString(locale())}</small>
      </h2>
      {f && (
        <>
          <p class="error">{f.message}</p>
          {f.source.length > 0 && (
            <figure class="source">
              <figcaption>
                {f.file}:{f.line}
              </figcaption>
              <pre>
                {f.source.map((l) => (
                  <span class={l.failed ? "failed" : undefined}>
                    <i>{l.line}</i>
                    {l.text}
                    {"\n"}
                  </span>
                ))}
              </pre>
            </figure>
          )}
          {(failed?.log || f.logs.length > 0) && (
            <figure class="source">
              <figcaption>{t("この段階の出力", "Output of this step")}</figcaption>
              <pre
                class="output"
                // The end has the reason.
                ref={(el) => {
                  if (el) el.scrollTop = el.scrollHeight;
                }}
              >
                {failed?.log || f.logs.join("\n")}
              </pre>
            </figure>
          )}
        </>
      )}
      {b.status === "running" && <Spinner>{t("ビルドしています。終わると、段階ごとの時間が出ます", "Building. The time of each step shows up when it is done")}</Spinner>}
      {error && <p class="error">{error}</p>}
      {b.status !== "running" && !steps && !error && <Spinner>{t("段階を読んでいます", "Reading the steps")}</Spinner>}
      {steps && steps.length > 0 && (
        <div class="scroll">
          <table class="list steps">
            <thead>
              <tr>
                <th>{t("段階", "Step")}</th>
                <th>{t("時間", "Time")}</th>
              </tr>
            </thead>
            <tbody>
              {steps.map((s) => (
                <tr>
                  <td>
                    {s.log ? (
                      <details>
                        <summary>
                          <code>{s.name}</code>
                        </summary>
                        <pre>{s.log}</pre>
                      </details>
                    ) : (
                      <code>{s.name}</code>
                    )}
                    {s.error && <span class="tag bad">{t("失敗", "Failed")}</span>}
                  </td>
                  <td class="time">
                    {s.cached ? (
                      <span class="muted">{t("キャッシュ", "Cached")}</span>
                    ) : (
                      <>
                        <span class="bar" style={{ width: `${Math.max(2, (s.seconds / longest) * 120)}px` }} /> {duration(s.seconds)}
                      </>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
