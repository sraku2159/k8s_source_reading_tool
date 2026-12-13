import { Code, ConnectError } from "@connectrpc/connect";
import type { ClusterClient } from "../../api/client";
import type { LogKind, LogStreamEvent } from "./logLines";

/** 流れが切れてから開き直すまでの最初の待ち。続けて切れるたびに2倍にし、maxRetryDelayMs で止める。 */
export const defaultRetryDelayMs = 1_000;
export const defaultMaxRetryDelayMs = 10_000;

export interface LogStreamOptions {
  signal: AbortSignal;
  retryDelayMs?: number;
  maxRetryDelayMs?: number;
}

/** 開き直しても同じ誤りになるもの（知らないコンポーネント、受け付けられない種類）。 */
const permanentCodes: ReadonlySet<Code> = new Set([Code.NotFound, Code.InvalidArgument]);

/**
 * component の kind のログの流れを読み、起きたことを順に返す。流れが終わるか切れたら、待ってから開き直す
 * （開き直すと、サーバーはそれまでのログを最初から送り直す）。開き直しても同じ誤りになるときは、failed を
 * 返して終わる。signal で中断すると終わる。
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
  let delay = firstDelay;
  while (!signal.aborted) {
    try {
      let opened = false;
      for await (const res of cluster.watchLogs({ component, kind }, { signal })) {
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
      yield { type: "failed", error: { code: e.code, message: e.rawMessage, retrying } };
      if (!retrying) {
        return;
      }
    }
    await sleep(delay, signal);
    delay = Math.min(delay * 2, maxDelay);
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
