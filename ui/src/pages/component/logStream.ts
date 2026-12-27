import { Code, ConnectError } from "@connectrpc/connect";
import type { ClusterClient } from "../../api/client";
import { sleep } from "../../api/sleep";
import { defaultHeartbeatTimeoutMs, readWatched } from "../../api/watchedStream";
import type { LogKind, LogStreamEvent } from "./logLines";
import { failureReason, originalError } from "../../api/failure";

/** ストリームが切れてから開き直すまでの最初の待ち。続けて切れるたびに2倍にし、maxRetryDelayMs で止める。 */
export const defaultRetryDelayMs = 1_000;
export const defaultMaxRetryDelayMs = 10_000;

export interface LogStreamOptions {
  signal: AbortSignal;
  retryDelayMs?: number;
  maxRetryDelayMs?: number;
  /** 何も届かなければ切れたとみなす長さ。デフォルトは defaultHeartbeatTimeoutMs。 */
  heartbeatTimeoutMs?: number;
}

/** 開き直しても同じエラーになるもの（知らないコンポーネント、受け付けられない種類）。 */
const permanentCodes: ReadonlySet<Code> = new Set([Code.NotFound, Code.InvalidArgument]);

/**
 * component の kind のログのストリームを読み、起きたことを順に返す。ストリームが終わるか切れたら、待ってから開き直す
 * （開き直すと、サーバーはそれまでのログを最初から送り直す）。つないだままにするための空の応答も届かなくなったら、切れたとみなす。
 * 開き直しても同じエラーになるときは、failed を返して終わる。signal で中断すると終わる。
 */
export async function* watchLogStream(
  cluster: Pick<ClusterClient, "watchLogs">,
  component: string,
  kind: LogKind,
  options: LogStreamOptions,
): AsyncGenerator<LogStreamEvent, void, undefined> {
  const { signal } = options;
  const firstDelay = options.retryDelayMs ?? defaultRetryDelayMs;
  const maxDelay = options.maxRetryDelayMs ?? defaultMaxRetryDelayMs;
  const timeoutMs = options.heartbeatTimeoutMs ?? defaultHeartbeatTimeoutMs;
  let delay = firstDelay;
  while (!signal.aborted) {
    try {
      let opened = false;
      const responses = readWatched((attempt) => cluster.watchLogs({ component, kind }, { signal: attempt }), {
        signal,
        timeoutMs,
      });
      for await (const res of responses) {
        if (!opened) {
          opened = true;
          delay = firstDelay;
          yield { type: "opened" };
          if (res.lines.length === 0) {
            continue;
          }
        }
        yield { type: "received", lines: res.lines };
      }
    } catch (err) {
      if (signal.aborted) {
        return;
      }
      const e = ConnectError.from(err);
      const retrying = !permanentCodes.has(e.code);
      yield {
        type: "failed",
        error: { code: e.code, reason: failureReason(err), detail: originalError(err), retrying },
      };
      if (!retrying) {
        return;
      }
    }
    await sleep(delay, signal);
    delay = Math.min(delay * 2, maxDelay);
  }
}
