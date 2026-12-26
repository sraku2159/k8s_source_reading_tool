import { Code, ConnectError } from "@connectrpc/connect";
import { FailureError, plainNotice, originalError, type FailureNotice } from "../../api/failure";
import type { Frame, FrameValues, Value } from "../../gen/common/v1/common_pb";
import type { SnapshotGoroutine } from "../../gen/ui/v1/ui_pb";

/**
 * コアダンプの中を読む操作。全コンポーネントのスナップショットのダンプと、詳しく記録する関数の入口で取った
 * スナップショットは、どちらも同じ形で読めるので、goroutine の一覧とスタックを出す部品（DumpGoroutines）はこれだけを使う。
 * 読み方の違い（どの API を呼ぶか、誤りの説明）は、作る側（useSnapshotDumpReader、useCaptureDumpReader）が持つ。
 */
export interface DumpReader {
  /** どのダンプかを表す文字列。これが変わったら読み直す。 */
  key: string;
  /** スタックのフレームからソースを開くときのコンポーネント。 */
  component: string;
  goroutines(signal: AbortSignal): Promise<SnapshotGoroutine[]>;
  stack(goroutine: bigint, signal: AbortSignal): Promise<{ frames: Frame[]; values: FrameValues[] }>;
  /** まだ読んでいない値の中身を読む。読めなかったときは、表示する知らせを持つ FailureError で reject する。 */
  loadValue(ref: string): Promise<Value>;
  /** 操作 action（例: スタックの取得）に失敗したときの知らせ。 */
  describeError(action: string, err: unknown): FailureNotice;
}

/** 一度に並べる goroutine の数の上限。kube-apiserver は数千の goroutine を持つことがあるので、超えた分は絞り込んでもらう。 */
export const goroutineLimit = 200;

/** 右のパネルにスタックを出す goroutine の ID を持つ、URL のクエリの名前。 */
export const goroutineParam = "goroutine";

/**
 * クエリの値を、右のパネルに出す goroutine の ID にする。ないときや、0 以上の整数でないときは fallback
 * （詳しく記録する関数を呼んだ goroutine など）を返す。
 */
export function parseGoroutine(value: string | null, fallback?: bigint): bigint | undefined {
  return value !== null && /^\d+$/.test(value) ? BigInt(value) : fallback;
}

/**
 * goroutine を query で絞り込む。query が空なら全部。いまいる関数、そのファイル、goroutine を始めた関数、ID の
 * どれかに query を含むもの（大文字と小文字は区別しない）を、元の順のまま返す。
 */
export function filterGoroutines(goroutines: readonly SnapshotGoroutine[], query: string): SnapshotGoroutine[] {
  const q = query.trim().toLowerCase();
  if (q === "") {
    return [...goroutines];
  }
  return goroutines.filter((g) =>
    [g.current?.function ?? "", g.current?.file ?? "", g.start, g.id.toString()].some((s) =>
      s.toLowerCase().includes(q),
    ),
  );
}

/**
 * 並べる順。first の goroutine（入口に当たった goroutine など）があれば先頭に出し、ほかは元の順のまま。
 */
export function putFirst(goroutines: readonly SnapshotGoroutine[], first: bigint | undefined): SnapshotGoroutine[] {
  if (first === undefined) {
    return [...goroutines];
  }
  return [...goroutines.filter((g) => g.id === first), ...goroutines.filter((g) => g.id !== first)];
}

/**
 * 値の中身を読めなかったときの文。not_found は、使われないまま時間がたってダンプを開き直したため、前に受け取った
 * 参照が使えなくなったことを表す。ほかの種類は describeError に任せる。
 */
export function describeLoadValueError(err: unknown, describeError: DumpReader["describeError"]): FailureNotice {
  const e = ConnectError.from(err);
  if (e.code === Code.NotFound) {
    return {
      text: "中身を読めませんでした。ダンプを開き直したため、この値はもう読めません。スタックを開き直してください。",
      detail: originalError(e),
    };
  }
  return describeError("中身の読み込み", err);
}

/** 読んだ値が空の応答なら投げ、読めなかったら describeLoadValueError の文で投げる。loadValue を作る側で使う。 */
export function loadedValue(
  load: Promise<{ value?: Value }>,
  describeError: DumpReader["describeError"],
): Promise<Value> {
  return load.then(
    (res) => {
      if (!res.value) {
        throw new FailureError(plainNotice("中身を読めませんでした（空の応答）。"));
      }
      return res.value;
    },
    (err: unknown) => {
      throw new FailureError(describeLoadValueError(err, describeError));
    },
  );
}
