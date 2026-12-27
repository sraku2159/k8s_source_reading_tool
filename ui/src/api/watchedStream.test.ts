import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { sleep } from "./sleep";
import { readWatched } from "./watchedStream";

/** 中断されるまで待ち、本物のクライアントと同じくエラーで終わる。 */
const untilAborted = (signal: AbortSignal) =>
  new Promise<never>((_, reject) => {
    const fail = () => reject(new ConnectError("aborted", Code.Canceled));
    if (signal.aborted) {
      fail();
    } else {
      signal.addEventListener("abort", fail, { once: true });
    }
  });

const never = new AbortController().signal;

/** stream を最後まで読み、届いたものと、終わらせたエラーの種類を返す。each は1つ受け取るたびに行う。 */
async function readAll(stream: AsyncIterable<number>, each: () => Promise<void> = async () => {}) {
  const got: number[] = [];
  try {
    for await (const n of stream) {
      got.push(n);
      await each();
    }
  } catch (err) {
    return { got, code: ConnectError.from(err).code };
  }
  return { got };
}

describe("readWatched", () => {
  it("passes on everything and ends with the stream", async () => {
    const stream = readWatched(
      async function* () {
        yield 1;
        yield 2;
      },
      { signal: never, timeoutMs: 1000 },
    );
    expect(await readAll(stream)).toEqual({ got: [1, 2] });
  });

  it.each([
    ["throws when it is aborted", untilAborted],
    ["just ends when it is aborted", (signal: AbortSignal) => untilAborted(signal).catch(() => {})],
  ])("closes a silent stream and tells the time ran out, when the stream %s", async (_, wait) => {
    let closed = false;
    const stream = readWatched(
      async function* (signal) {
        yield 1;
        try {
          await wait(signal);
        } finally {
          closed = signal.aborted;
        }
      },
      { signal: never, timeoutMs: 20 },
    );
    expect(await readAll(stream)).toEqual({ got: [1], code: Code.DeadlineExceeded });
    expect(closed).toBe(true);
  });

  it("does not count the time the reader takes", async () => {
    const stream = readWatched(
      async function* () {
        yield 1;
        yield 2;
      },
      { signal: never, timeoutMs: 20 },
    );
    expect(await readAll(stream, () => sleep(60, never))).toEqual({ got: [1, 2] });
  });

  it("passes on the error of the stream, and the abort of the caller", async () => {
    const broken = readWatched(
      async function* () {
        yield 1;
        throw new ConnectError("gone", Code.Unavailable);
      },
      { signal: never, timeoutMs: 1000 },
    );
    expect(await readAll(broken)).toEqual({ got: [1], code: Code.Unavailable });

    const controller = new AbortController();
    const aborted = readWatched(
      async function* (signal) {
        yield 1;
        await untilAborted(signal);
      },
      { signal: controller.signal, timeoutMs: 1000 },
    );
    expect(await readAll(aborted, async () => controller.abort())).toEqual({ got: [1], code: Code.Canceled });
  });
});
