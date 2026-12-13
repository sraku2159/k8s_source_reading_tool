import { Code, ConnectError } from "@connectrpc/connect";
import type { EventsDropped, UIEvent } from "../gen/ui/v1/ui_pb";
import type { EventClient } from "./client";

/** 何も来なければ流れが切れたとみなす長さ（api/ui/v1 の WatchEvents の決まり）。 */
export const defaultHeartbeatTimeoutMs = 45_000;

/** 流れが切れてから求め直すまでの待ち。 */
export const defaultRetryDelayMs = 1_000;

export interface WatchOptions {
  /** 読むのをやめるときに中断する。 */
  signal: AbortSignal;
  /** 何も来なければ切れたとみなす長さ。既定は defaultHeartbeatTimeoutMs。 */
  heartbeatTimeoutMs?: number;
  /** 切れてから求め直すまでの待ち。既定は defaultRetryDelayMs。 */
  retryDelayMs?: number;
  /** 続きから送るべきイベントが欠けたときに呼ぶ。UI は状態を取り直す（GetStatus など）。 */
  onDropped?: (dropped: EventsDropped) => void;
}

/**
 * イベントの流れを読み、UIEvent を順に返す。流れが切れたら（誤り、終わり、何も来ない）、受け取った最後の
 * UIEvent の id を after にして求め直すので、取りこぼしたイベントも続きから届く。signal で中断すると終わる。
 * ブラウザのタブごとに1本だけ張る（HTTP/1.1 の同時の接続の数の上限のため）。
 */
export async function* watchEvents(
  client: EventClient,
  options: WatchOptions,
): AsyncGenerator<UIEvent, void, undefined> {
  const { signal, onDropped } = options;
  const heartbeatTimeoutMs = options.heartbeatTimeoutMs ?? defaultHeartbeatTimeoutMs;
  const retryDelayMs = options.retryDelayMs ?? defaultRetryDelayMs;
  let after = "";
  while (!signal.aborted) {
    const attempt = new AbortController();
    const abortAttempt = () => attempt.abort();
    signal.addEventListener("abort", abortAttempt, { once: true });
    let timer: ReturnType<typeof setTimeout> | undefined;
    const stopWatchdog = () => clearTimeout(timer);
    const startWatchdog = () => {
      stopWatchdog();
      timer = setTimeout(abortAttempt, heartbeatTimeoutMs);
    };
    try {
      startWatchdog();
      for await (const res of client.watchEvents({ after }, { signal: attempt.signal })) {
        switch (res.message.case) {
          case "event":
            after = res.message.value.id;
            // 読み手に渡すのを待っているあいだは、何も来なくても切れたとはみなさない。
            stopWatchdog();
            yield res.message.value;
            break;
          case "dropped":
            onDropped?.(res.message.value);
            break;
        }
        startWatchdog();
      }
    } catch (err) {
      if (signal.aborted) {
        return;
      }
      // after が受け付けられないときは、最初から求め直す（同じ誤りを繰り返さないため）。
      if (ConnectError.from(err).code === Code.InvalidArgument) {
        after = "";
      }
    } finally {
      stopWatchdog();
      signal.removeEventListener("abort", abortAttempt);
    }
    await sleep(retryDelayMs, signal);
  }
}

/** ms だけ待つ。signal で中断したら、すぐに戻る。 */
function sleep(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal.aborted) {
      resolve();
      return;
    }
    const done = () => {
      clearTimeout(timer);
      signal.removeEventListener("abort", done);
      resolve();
    };
    const timer = setTimeout(done, ms);
    signal.addEventListener("abort", done, { once: true });
  });
}
