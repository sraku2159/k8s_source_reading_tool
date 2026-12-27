import { Code, ConnectError } from "@connectrpc/connect";

/**
 * 何も届かなければストリームが切れたとみなす長さ。バックエンドは、伝えることがなくても 15 秒ごとに空の通知を送る（api/ui/v1 の
 * WatchEvents の Heartbeat と、WatchLogs の空の応答）ので、その3回分にする。
 */
export const defaultHeartbeatTimeoutMs = 45_000;

/**
 * open で開いたストリームを読み、届いたものを順に返す。signal で中断すると、open に渡した signal も中断する。
 * 接続が切れても、スリープのあとなどはブラウザに伝わらないことがある。timeoutMs のあいだ何も届かなければ切れたとみなし、
 * ストリームを閉じて deadline_exceeded のエラーを投げる。読み手に渡すのを待っているあいだは数えない。
 */
export async function* readWatched<T>(
  open: (signal: AbortSignal) => AsyncIterable<T>,
  { signal, timeoutMs }: { signal: AbortSignal; timeoutMs: number },
): AsyncGenerator<T, void, undefined> {
  const silence = new AbortController();
  let timer: ReturnType<typeof setTimeout> | undefined;
  const watch = () => {
    timer = setTimeout(() => silence.abort(), timeoutMs);
  };
  try {
    watch();
    for await (const message of open(AbortSignal.any([signal, silence.signal]))) {
      clearTimeout(timer);
      yield message;
      watch();
    }
  } catch (err) {
    if (!silence.signal.aborted) {
      throw err;
    }
  } finally {
    clearTimeout(timer);
  }
  if (silence.signal.aborted) {
    throw new ConnectError(`nothing came for ${timeoutMs} ms`, Code.DeadlineExceeded);
  }
}
