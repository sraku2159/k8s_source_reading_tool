import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { EventsDroppedSchema, type EventsDropped, type UIEvent } from "../gen/ui/v1/ui_pb";
import type { EventClient } from "./client";
import { sleep } from "./sleep";
import { defaultHeartbeatTimeoutMs, readWatched } from "./watchedStream";

/** ストリームが切れてから求め直すまでの待ち。 */
export const defaultRetryDelayMs = 1_000;

export interface WatchOptions {
  /** 読むのをやめるときに中断する。 */
  signal: AbortSignal;
  /** 何も来なければ切れたとみなす長さ。デフォルトは defaultHeartbeatTimeoutMs。 */
  heartbeatTimeoutMs?: number;
  /** 切れてから求め直すまでの待ち。デフォルトは defaultRetryDelayMs。 */
  retryDelayMs?: number;
  /**
   * 続きから送るべきイベントが欠けたときに呼ぶ。何も受け取らないままストリームが切れて、つなぎ直したときも呼ぶ（続きを
   * 指定できず、そのあいだにバックエンドが起動し直したかどうかも分からないため）。UI は状態を取り直す（GetStatus など）。
   */
  onDropped?: (dropped: EventsDropped) => void;
}

/**
 * イベントのストリームを読み、UIEvent を順に返す。ストリームが切れたら（エラー、終わり、何も来ない）、受け取った最後の
 * UIEvent の id を after にして求め直すので、取りこぼしたイベントも続きから届く。signal で中断すると終わる。
 * ブラウザのタブごとに1本だけ張る（HTTP/1.1 の同時の接続の数の上限のため）。
 */
export async function* watchEvents(
  client: EventClient,
  options: WatchOptions,
): AsyncGenerator<UIEvent, void, undefined> {
  const { signal, onDropped } = options;
  const timeoutMs = options.heartbeatTimeoutMs ?? defaultHeartbeatTimeoutMs;
  const retryDelayMs = options.retryDelayMs ?? defaultRetryDelayMs;
  let after = "";
  // connected は、前にストリームがつながったことがあるか。
  let connected = false;
  while (!signal.aborted) {
    try {
      let lost = connected && after === "";
      const messages = readWatched((attempt) => client.watchEvents({ after }, { signal: attempt }), {
        signal,
        timeoutMs,
      });
      for await (const res of messages) {
        connected = true;
        if (lost) {
          lost = false;
          onDropped?.(create(EventsDroppedSchema));
        }
        switch (res.message.case) {
          case "event":
            after = res.message.value.id;
            yield res.message.value;
            break;
          case "dropped":
            onDropped?.(res.message.value);
            break;
        }
      }
    } catch (err) {
      if (signal.aborted) {
        return;
      }
      // after が受け付けられないときは、最初から求め直す（同じエラーを繰り返さないため）。
      if (ConnectError.from(err).code === Code.InvalidArgument) {
        after = "";
      }
    }
    await sleep(retryDelayMs, signal);
  }
}
