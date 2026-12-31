// The data of a project: save it, and go back to it (F-44).
import { useEffect, useState } from "preact/hooks";
import { on } from "../native";
import { api, type DataVolume, type Project, type ProjectData, type SavedSnapshot } from "./api";
import { ago, bytes, shortDir } from "./format";
import { Dialog, message, Spinner, useBusy } from "./ui";

export function Data({ project }: { project: Project }) {
  const [data, setData] = useState<ProjectData | null>(null);
  const [error, setError] = useState("");
  const [sizes, setSizes] = useState<Record<string, number>>({});
  const [dialog, setDialog] = useState<{ kind: "save" } | { kind: "restore" | "remove"; snapshot: SavedSnapshot } | null>(null);
  const [round, setRound] = useState(0);
  const key = project.volumes.join();
  useEffect(() => {
    let stopped = false;
    api.projectData(project.name).then(
      (d) => !stopped && (setData(d), setError("")),
      (e) => !stopped && setError(message(e)),
    );
    api.volumeSizes().then(
      (s) => !stopped && setSizes(s),
      () => {}, // the sizes are extra
    );
    return () => {
      stopped = true;
    };
  }, [project.name, key, round]);
  const close = () => {
    setDialog(null);
    setRound(round + 1);
  };
  if (error) return <p class="error">{error}</p>;
  if (!data) return <Spinner>調べています</Spinner>;
  return (
    <div class="data">
      <section>
        <header class="top">
          <h2>保存したデータ</h2>
          <button type="button" class="primary" disabled={data.volumes.length === 0} onClick={() => setDialog({ kind: "save" })}>
            いまのデータを保存…
          </button>
        </header>
        <p class="muted">
          {data.volumes.length === 0
            ? "保存できるボリュームがありません。Compose ファイルで名前を付けたボリュームが対象です。"
            : "ボリュームの中身をこの PC のファイルに保存し、あとでその時点に戻せます。同じリポジトリのほかの worktree で保存したものも使えます。"}
        </p>
        {data.snapshots.length > 0 && (
          <div class="scroll">
            <table class="list">
              <thead>
                <tr>
                  <th>名前</th>
                  <th>保存した日時</th>
                  <th>ボリューム</th>
                  <th class="num">大きさ</th>
                  <th class="right" />
                </tr>
              </thead>
              <tbody>
                {data.snapshots.map((s) => (
                  <tr key={s.id}>
                    <td>
                      <b>{s.name}</b> {s.auto && <span class="tag">自動</span>}
                      {s.project !== project.name && <small title={s.dir}> {s.project} で保存</small>}
                    </td>
                    <td title={new Date(s.created).toLocaleString()}>
                      {new Date(s.created).toLocaleString([], { dateStyle: "short", timeStyle: "short" })} <small>({ago(s.created)})</small>
                    </td>
                    <td>{s.volumes.map((v) => v.short).join("、")}</td>
                    <td class="num">{bytes(s.size)}</td>
                    <td class="right">
                      <span class="actions">
                        <button type="button" disabled={!s.usable} title={s.usable ? "" : s.warnings.join("\n")} onClick={() => setDialog({ kind: "restore", snapshot: s })}>
                          この時点に戻す…
                        </button>
                        <button type="button" onClick={() => setDialog({ kind: "remove", snapshot: s })}>
                          削除…
                        </button>
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      {(data.volumes.length > 0 || data.others.length > 0) && (
        <section>
          <h2>いまのデータ</h2>
          <div class="scroll">
            <table class="list">
              <thead>
                <tr>
                  <th>ボリューム</th>
                  <th>使うサービス</th>
                  <th class="num">大きさ</th>
                </tr>
              </thead>
              <tbody>
                {data.volumes.map((v) => (
                  <tr key={v.name}>
                    <td title={v.name}>
                      <b>{v.short}</b>
                    </td>
                    <td>{v.services.join("、")}</td>
                    <td class="num">{v.name in sizes ? bytes(sizes[v.name]) : ""}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {data.others.length > 0 && (
            <details>
              <summary>保存しない場所 {data.others.length} 件(フォルダ、匿名ボリューム、ほかのプロジェクトのボリューム)</summary>
              <ul>
                {data.others.map((m) => (
                  <li>
                    <code>{m.target}</code> <small>← {m.type === "bind" ? shortDir(m.source) : `ボリューム ${m.name.slice(0, 20)}`}</small>
                  </li>
                ))}
              </ul>
            </details>
          )}
        </section>
      )}
      {dialog?.kind === "save" && <SaveDialog project={project.name} data={data} sizes={sizes} onClose={close} />}
      {dialog?.kind === "restore" && <RestoreDialog project={project.name} data={data} snapshot={dialog.snapshot} onClose={close} />}
      {dialog?.kind === "remove" && <RemoveSnapshotDialog project={project.name} snapshot={dialog.snapshot} onClose={close} />}
    </div>
  );
}

function Working() {
  const [step, setStep] = useState({ text: "始めています", bytes: 0 });
  useEffect(() => on("snapshot:progress", (d) => setStep(d as { text: string; bytes: number })), []);
  return (
    <Spinner>
      {step.text}
      {step.bytes > 0 && `(${bytes(step.bytes)})`}
    </Spinner>
  );
}

const usersOf = (volumes: DataVolume[]): string => [...new Set(volumes.flatMap((v) => v.services))].join("、");

function SaveDialog({ project, data, sizes, onClose }: { project: string; data: ProjectData; sizes: Record<string, number>; onClose: () => void }) {
  const [name, setName] = useState("");
  const [picked, setPicked] = useState(new Set(data.volumes.map((v) => v.short)));
  const [busy, error, run] = useBusy();
  const volumes = data.volumes.filter((v) => picked.has(v.short));
  const start = () =>
    run(async () => {
      await api.saveSnapshot(project, name, [...picked]);
      onClose();
    });
  return (
    <Dialog title="いまのデータを保存" locked={busy} onClose={onClose}>
      {busy ? (
        <Working />
      ) : (
        <form
          id="save"
          onSubmit={(e) => {
            e.preventDefault();
            void start();
          }}
        >
          <label class="field">
            名前
            <input type="text" value={name} placeholder="省くと、いまの日時" maxLength={80} onInput={(e) => setName(e.currentTarget.value)} />
          </label>
          {data.volumes.map((v) => (
            <label class="choice">
              <input
                type="checkbox"
                checked={picked.has(v.short)}
                onChange={(e) => {
                  const next = new Set(picked);
                  if (e.currentTarget.checked) next.add(v.short);
                  else next.delete(v.short);
                  setPicked(next);
                }}
              />
              <span>
                {v.short}
                {v.name in sizes && `(${bytes(sizes[v.name])})`}
              </span>
            </label>
          ))}
          {volumes.length > 0 && <p class="note">保存する間、{usersOf(volumes)} が動いていれば止め、終わったら起動します。</p>}
        </form>
      )}
      {error && <p class="error">{error}</p>}
      <div class="buttons">
        <button type="button" disabled={busy} onClick={onClose}>
          やめる
        </button>
        <button type="submit" form="save" class="primary" disabled={busy || picked.size === 0}>
          保存する
        </button>
      </div>
    </Dialog>
  );
}

function RestoreDialog({ project, data, snapshot: s, onClose }: { project: string; data: ProjectData; snapshot: SavedSnapshot; onClose: () => void }) {
  const [busy, error, run] = useBusy();
  const volumes = data.volumes.filter((v) => s.volumes.some((w) => w.short === v.short));
  return (
    <Dialog title={`「${s.name}」の時点に戻す`} locked={busy} onClose={onClose}>
      {busy ? (
        <Working />
      ) : (
        <>
          <p>
            {volumes.map((v) => v.short).join("、")} の中身を、{new Date(s.created).toLocaleString()} に保存したものに入れ替えます。
          </p>
          {s.warnings.map((w) => (
            <p class="note">{w}</p>
          ))}
          <p>いまの中身は、はじめに「巻き戻す前」として保存します。残すのは、最後の1回分だけです。</p>
          <p>{usersOf(volumes)} が動いていれば止め、終わったら起動します。</p>
        </>
      )}
      {error && <p class="error">{error}</p>}
      <div class="buttons">
        <button type="button" disabled={busy} onClick={onClose}>
          {error ? "閉じる" : "やめる"}
        </button>
        <button
          type="button"
          class="primary"
          disabled={busy}
          onClick={() =>
            void run(async () => {
              await api.restoreSnapshot(project, s.id);
              onClose();
            })
          }
        >
          この時点に戻す
        </button>
      </div>
    </Dialog>
  );
}

function RemoveSnapshotDialog({ project, snapshot: s, onClose }: { project: string; snapshot: SavedSnapshot; onClose: () => void }) {
  const [busy, error, run] = useBusy();
  return (
    <Dialog title={`「${s.name}」を削除`} locked={busy} onClose={onClose}>
      <p>保存したファイル({bytes(s.size)})を消します。元に戻せません。いまのボリュームには影響しません。</p>
      {error && <p class="error">{error}</p>}
      <div class="buttons">
        <button type="button" disabled={busy} onClick={onClose}>
          やめる
        </button>
        <button
          type="button"
          class="danger"
          disabled={busy}
          onClick={() =>
            void run(async () => {
              await api.removeSnapshot(project, s.id);
              onClose();
            })
          }
        >
          削除する
        </button>
      </div>
    </Dialog>
  );
}
