// The data of a project: save it, and go back to it (F-44).
import { useEffect, useState } from "preact/hooks";
import { count, list, locale, paren, t } from "../i18n";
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
  if (!data) return <Spinner>{t("調べています", "Checking")}</Spinner>;
  return (
    <div class="data">
      <section>
        <header class="top">
          <h2>{t("保存したデータ", "Saved data")}</h2>
          <button type="button" class="primary" disabled={data.volumes.length === 0} onClick={() => setDialog({ kind: "save" })}>
            {t("いまのデータを保存…", "Save the current data…")}
          </button>
        </header>
        <p class="muted">
          {data.volumes.length === 0
            ? t("保存できるボリュームがありません。Compose ファイルで名前を付けたボリュームが対象です。", "There are no volumes that can be saved. Only volumes named in the Compose file can.")
            : t("ボリュームの中身をこの PC のファイルに保存し、あとでその時点に戻せます。同じリポジトリのほかの worktree で保存したものも使えます。", "Saves what is in the volumes to files on this computer, so that you can go back to it later. Data saved in another worktree of the same repository can be used too.")}
        </p>
        {data.snapshots.length > 0 && (
          <div class="scroll">
            <table class="list">
              <thead>
                <tr>
                  <th>{t("名前", "Name")}</th>
                  <th>{t("保存した日時", "Saved")}</th>
                  <th>{t("ボリューム", "Volume")}</th>
                  <th class="num">{t("大きさ", "Size")}</th>
                  <th class="right" />
                </tr>
              </thead>
              <tbody>
                {data.snapshots.map((s) => (
                  <tr key={s.id}>
                    <td>
                      <b>{s.name}</b> {s.auto && <span class="tag">{t("自動", "automatic")}</span>}
                      {s.project !== project.name && <small title={s.dir}> {t(`${s.project} で保存`, `saved in ${s.project}`)}</small>}
                    </td>
                    <td title={new Date(s.created).toLocaleString(locale())}>
                      {new Date(s.created).toLocaleString(locale(), { dateStyle: "short", timeStyle: "short" })} <small>({ago(s.created)})</small>
                    </td>
                    <td>{list(s.volumes.map((v) => v.short))}</td>
                    <td class="num">{bytes(s.size)}</td>
                    <td class="right">
                      <span class="actions">
                        <button type="button" disabled={!s.usable} title={s.usable ? "" : s.warnings.join("\n")} onClick={() => setDialog({ kind: "restore", snapshot: s })}>
                          {t("この時点に戻す…", "Go back to this…")}
                        </button>
                        <button type="button" onClick={() => setDialog({ kind: "remove", snapshot: s })}>
                          {t("削除…", "Remove…")}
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
          <h2>{t("いまのデータ", "Current data")}</h2>
          <div class="scroll">
            <table class="list">
              <thead>
                <tr>
                  <th>{t("ボリューム", "Volume")}</th>
                  <th>{t("使うサービス", "Used by")}</th>
                  <th class="num">{t("大きさ", "Size")}</th>
                </tr>
              </thead>
              <tbody>
                {data.volumes.map((v) => (
                  <tr key={v.name}>
                    <td title={v.name}>
                      <b>{v.short}</b>
                    </td>
                    <td>{list(v.services)}</td>
                    <td class="num">{v.name in sizes ? bytes(sizes[v.name]) : ""}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {data.others.length > 0 && (
            <details>
              <summary>{t(`保存しない場所 ${data.others.length} 件(フォルダ、匿名ボリューム、ほかのプロジェクトのボリューム)`, `${count(data.others.length, "place")} not saved (folders, anonymous volumes, volumes of other projects)`)}</summary>
              <ul>
                {data.others.map((m) => (
                  <li>
                    <code>{m.target}</code> <small>← {m.type === "bind" ? shortDir(m.source) : t(`ボリューム ${m.name.slice(0, 20)}`, `volume ${m.name.slice(0, 20)}`)}</small>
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
  const [step, setStep] = useState({ text: t("始めています", "Starting"), bytes: 0 });
  useEffect(() => on("snapshot:progress", (d) => setStep(d as { text: string; bytes: number })), []);
  return (
    <Spinner>
      {step.text}
      {step.bytes > 0 && paren(bytes(step.bytes))}
    </Spinner>
  );
}

const usersOf = (volumes: DataVolume[]): string => list([...new Set(volumes.flatMap((v) => v.services))]);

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
    <Dialog title={t("いまのデータを保存", "Save the current data")} locked={busy} onClose={onClose}>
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
            {t("名前", "Name")}
            <input type="text" value={name} placeholder={t("省くと、いまの日時", "default: the current time")} maxLength={80} onInput={(e) => setName(e.currentTarget.value)} />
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
                {v.name in sizes && paren(bytes(sizes[v.name]))}
              </span>
            </label>
          ))}
          {volumes.length > 0 && <p class="note">{t(`保存する間、${usersOf(volumes)} が動いていれば止め、終わったら起動します。`, `While saving, these are stopped if they run, and started again afterwards: ${usersOf(volumes)}.`)}</p>}
        </form>
      )}
      {error && <p class="error">{error}</p>}
      <div class="buttons">
        <button type="button" disabled={busy} onClick={onClose}>
          {t("やめる", "Cancel")}
        </button>
        <button type="submit" form="save" class="primary" disabled={busy || picked.size === 0}>
          {t("保存する", "Save")}
        </button>
      </div>
    </Dialog>
  );
}

function RestoreDialog({ project, data, snapshot: s, onClose }: { project: string; data: ProjectData; snapshot: SavedSnapshot; onClose: () => void }) {
  const [busy, error, run] = useBusy();
  const volumes = data.volumes.filter((v) => s.volumes.some((w) => w.short === v.short));
  return (
    <Dialog title={t(`「${s.name}」の時点に戻す`, `Go back to "${s.name}"`)} locked={busy} onClose={onClose}>
      {busy ? (
        <Working />
      ) : (
        <>
          <p>
            {t(
              `${list(volumes.map((v) => v.short))} の中身を、${new Date(s.created).toLocaleString(locale())} に保存したものに入れ替えます。`,
              `Replaces what is in ${list(volumes.map((v) => v.short))} with what was saved on ${new Date(s.created).toLocaleString(locale())}.`,
            )}
          </p>
          {s.warnings.map((w) => (
            <p class="note">{w}</p>
          ))}
          <p>{t("いまの中身は、はじめに「巻き戻す前」として保存します。残すのは、最後の1回分だけです。", "What is there now is first saved as \"Before restore\". Only the last one of these is kept.")}</p>
          <p>{t(`${usersOf(volumes)} が動いていれば止め、終わったら起動します。`, `These are stopped if they run, and started again afterwards: ${usersOf(volumes)}.`)}</p>
        </>
      )}
      {error && <p class="error">{error}</p>}
      <div class="buttons">
        <button type="button" disabled={busy} onClick={onClose}>
          {error ? t("閉じる", "Close") : t("やめる", "Cancel")}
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
          {t("この時点に戻す", "Go back to this")}
        </button>
      </div>
    </Dialog>
  );
}

function RemoveSnapshotDialog({ project, snapshot: s, onClose }: { project: string; snapshot: SavedSnapshot; onClose: () => void }) {
  const [busy, error, run] = useBusy();
  return (
    <Dialog title={t(`「${s.name}」を削除`, `Remove "${s.name}"`)} locked={busy} onClose={onClose}>
      <p>{t(`保存したファイル(${bytes(s.size)})を消します。元に戻せません。いまのボリュームには影響しません。`, `Deletes the saved files (${bytes(s.size)}). This cannot be undone. The current volumes are not affected.`)}</p>
      {error && <p class="error">{error}</p>}
      <div class="buttons">
        <button type="button" disabled={busy} onClick={onClose}>
          {t("やめる", "Cancel")}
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
          {t("削除する", "Remove")}
        </button>
      </div>
    </Dialog>
  );
}
