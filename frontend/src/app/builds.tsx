// The build history of a project (F-46).
import { useEffect, useState } from "preact/hooks";
import { api, type Build, type BuildStep, type Project } from "./api";
import { ago, duration } from "./format";
import { Empty, message, Spinner, StateMark } from "./ui";

const LABEL = { completed: "成功", failed: "失敗", running: "実行中", canceled: "中止" } as const;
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
  if (!builds) return <Spinner>履歴を読んでいます</Spinner>;
  if (builds.length === 0)
    return (
      <Empty title="ビルドの履歴はありません">
        <p>このプロジェクトのイメージをビルドすると、ここに出ます。エンジンが残している、最近のビルドだけです。</p>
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
              <th>結果</th>
              <th>サービス</th>
              <th>日時</th>
              <th class="num">時間</th>
              <th class="num">キャッシュ</th>
              <th>失敗したところ</th>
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
                <td title={new Date(b.started).toLocaleString()}>{ago(b.started)}</td>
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
    <section class="build" aria-label="選んだビルド">
      <h2>
        {b.service || b.name} のビルド <small>{new Date(b.started).toLocaleString()}</small>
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
              <figcaption>この段階の出力</figcaption>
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
      {b.status === "running" && <Spinner>ビルドしています。終わると、段階ごとの時間が出ます</Spinner>}
      {error && <p class="error">{error}</p>}
      {b.status !== "running" && !steps && !error && <Spinner>段階を読んでいます</Spinner>}
      {steps && steps.length > 0 && (
        <div class="scroll">
          <table class="list steps">
            <thead>
              <tr>
                <th>段階</th>
                <th>時間</th>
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
                    {s.error && <span class="tag bad">失敗</span>}
                  </td>
                  <td class="time">
                    {s.cached ? (
                      <span class="muted">キャッシュ</span>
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
