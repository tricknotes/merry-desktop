// Confirms and removes things (F-34).
import { useEffect, useState } from "preact/hooks";
import { on } from "../native";
import { api, type Item, type Kind, type Removal, type Removed } from "./api";
import { bytes, KIND_LABEL } from "./format";
import { Dialog, message, Spinner } from "./ui";

export interface Picked extends Item {
  gone: string;
}

const ORDER: Kind[] = ["container", "network", "volume", "image", "buildCache"];

export const countByKind = (items: Item[]): string =>
  ORDER.map((k) => [k, items.filter((i) => i.kind === k).length] as const)
    .filter(([, n]) => n > 0)
    .map(([k, n]) => (k === "buildCache" ? KIND_LABEL[k] : `${KIND_LABEL[k]} ${n}`))
    .join("・");

export const totalSize = (items: Item[]): number => items.reduce((sum, i) => sum + Math.max(0, i.size), 0);

export function RemoveDialog({ items, onClose }: { items: Picked[]; onClose: (removed: boolean) => void }) {
  const [step, setStep] = useState<"ask" | "busy" | "done">("ask");
  const [progress, setProgress] = useState({ done: 0, total: items.length });
  const [results, setResults] = useState<Removed[]>([]);
  const [error, setError] = useState("");
  useEffect(() => on("board:removing", (data) => setProgress(data as { done: number; total: number })), []);

  const data = items.filter((i) => i.data).sort((a, b) => b.size - a.size);
  const running = items.filter((i) => i.running);
  const start = async () => {
    setStep("busy");
    const removals: Removal[] = items.map((i) => ({ kind: i.kind, id: i.id, name: i.name, stop: i.running, gone: i.gone }));
    try {
      setResults((await api.remove(removals)) ?? []);
    } catch (e) {
      setError(message(e));
    }
    setStep("done");
  };

  const failed = results.filter((r) => r.error);
  const removed = results.filter((r) => !r.error);
  const freed = removed.reduce((sum, r) => {
    const item = items.find((i) => i.kind === r.kind && i.id === r.id);
    return sum + Math.max(0, item?.size ?? 0);
  }, 0);

  if (step === "ask") {
    return (
      <Dialog title={`${items.length} 件を削除しますか?`} onClose={() => onClose(false)}>
        <p>
          {countByKind(items)}
          {totalSize(items) > 0 && `(約 ${bytes(totalSize(items))})`}
        </p>
        {running.length > 0 && <p class="note">動いているコンテナ {running.length} 個を、停止してから削除します。</p>}
        {data.length > 0 ? (
          <div class="danger-box">
            <p>
              <b>次のボリュームのデータは、元に戻せません。</b>
            </p>
            <ul>
              {data.map((i) => (
                <li>
                  <code>{i.name}</code> <small>{bytes(i.size)}</small>
                </li>
              ))}
            </ul>
          </div>
        ) : (
          <p class="muted">ボリュームのデータは消えません。</p>
        )}
        <div class="buttons">
          <button type="button" onClick={() => onClose(false)}>
            やめる
          </button>
          <button type="button" class="danger" onClick={start}>
            {items.length} 件を削除
          </button>
        </div>
      </Dialog>
    );
  }
  if (step === "busy") {
    return (
      <Dialog title="削除しています" locked onClose={() => {}}>
        <progress max={progress.total} value={progress.done} />
        <Spinner>
          {progress.done} / {progress.total}
        </Spinner>
      </Dialog>
    );
  }
  return (
    <Dialog title={removed.length > 0 ? `${removed.length} 件を削除しました` : "削除できませんでした"} onClose={() => onClose(true)}>
      {freed > 0 && <p>約 {bytes(freed)} が空きました。</p>}
      {error && <p class="error">{error}</p>}
      {failed.length > 0 && (
        <>
          <p>{failed.length} 件は残っています。</p>
          <ul class="failures">
            {failed.map((r) => (
              <li>
                <b>{r.name || r.id}</b>
                <br />
                <small>{r.error}</small>
              </li>
            ))}
          </ul>
        </>
      )}
      <div class="buttons">
        <button type="button" class="primary" onClick={() => onClose(true)}>
          閉じる
        </button>
      </div>
    </Dialog>
  );
}
