import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport, type HandlerContext } from "@connectrpc/connect";
import { describe, expect, it, vi } from "vitest";
import {
  EventService,
  UIEventSchema,
  WatchEventsResponseSchema,
  type WatchEventsRequest,
  type WatchEventsResponse,
} from "../gen/ui/v1/ui_pb";
import { createEventClient } from "./client";
import { watchEvents } from "./events";

const heartbeat = (): WatchEventsResponse =>
  create(WatchEventsResponseSchema, { message: { case: "heartbeat", value: {} } });

const event = (id: string): WatchEventsResponse =>
  create(WatchEventsResponseSchema, {
    message: { case: "event", value: create(UIEventSchema, { id, kind: "log", data: "{}" }) },
  });

const dropped = (after: bigint, oldest: bigint): WatchEventsResponse =>
  create(WatchEventsResponseSchema, { message: { case: "dropped", value: { after, oldest } } });

/** 中断されるまで待つ（ストリームを開いたまま、何も送らない）。 */
const untilAborted = (ctx: HandlerContext) =>
  new Promise<void>((resolve) => ctx.signal.addEventListener("abort", () => resolve(), { once: true }));

type Handler = (req: WatchEventsRequest, ctx: HandlerContext) => AsyncIterable<WatchEventsResponse>;

/** handlers を呼ばれた順に使うフェイクのサーバーと、渡された after の記録を返す。 */
function fakeServer(handlers: Handler[]) {
  const afters: string[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(EventService, {
      watchEvents(req, ctx) {
        const handler = handlers[Math.min(afters.length, handlers.length - 1)];
        afters.push(req.after);
        return handler(req, ctx);
      },
    });
  });
  return { client: createEventClient(transport), afters };
}

async function take(stream: AsyncGenerator<{ id: string }>, n: number): Promise<string[]> {
  const ids: string[] = [];
  for await (const e of stream) {
    ids.push(e.id);
    if (ids.length === n) {
      break;
    }
  }
  return ids;
}

describe("watchEvents", () => {
  it("切れたら、受け取った最後の id から求め直す", async () => {
    const seen: bigint[] = [];
    const { client, afters } = fakeServer([
      async function* () {
        yield heartbeat();
        yield event("g-1");
        yield event("g-2");
        throw new ConnectError("gone", Code.Unavailable);
      },
      async function* (_req, ctx) {
        yield heartbeat();
        yield dropped(2n, 5n);
        yield event("g-5");
        await untilAborted(ctx);
      },
    ]);
    const controller = new AbortController();
    const ids = await take(
      watchEvents(client, { signal: controller.signal, retryDelayMs: 0, onDropped: (d) => seen.push(d.oldest) }),
      3,
    );
    controller.abort();
    expect(ids).toEqual(["g-1", "g-2", "g-5"]);
    expect(afters).toEqual(["", "g-2"]);
    expect(seen).toEqual([5n]);
  });

  it("何も来なければ切れたとみなして求め直す", async () => {
    const { client, afters } = fakeServer([
      async function* (_req, ctx) {
        yield heartbeat();
        await untilAborted(ctx);
      },
      async function* (_req, ctx) {
        yield event("g-1");
        await untilAborted(ctx);
      },
    ]);
    const controller = new AbortController();
    const onDropped = vi.fn();
    const ids = await take(
      watchEvents(client, { signal: controller.signal, retryDelayMs: 0, heartbeatTimeoutMs: 20, onDropped }),
      1,
    );
    controller.abort();
    expect(ids).toEqual(["g-1"]);
    // 続きを指定できないので、つなぎ直したら状態を取り直させる。
    expect(onDropped).toHaveBeenCalledTimes(1);
    expect(afters).toEqual(["", ""]);
  });

  it("after を断られたら、最初から求め直す", async () => {
    const { client, afters } = fakeServer([
      async function* () {
        yield event("g-1");
        throw new ConnectError("gone", Code.Unavailable);
      },
      async function* () {
        yield* [];
        throw new ConnectError("bad after", Code.InvalidArgument);
      },
      async function* (_req, ctx) {
        yield event("h-1");
        await untilAborted(ctx);
      },
    ]);
    const controller = new AbortController();
    const ids = await take(watchEvents(client, { signal: controller.signal, retryDelayMs: 0 }), 2);
    controller.abort();
    expect(ids).toEqual(["g-1", "h-1"]);
    expect(afters).toEqual(["", "g-1", ""]);
  });

  it("中断したら終わる", async () => {
    const { client } = fakeServer([
      async function* (_req, ctx) {
        yield heartbeat();
        await untilAborted(ctx);
      },
    ]);
    const controller = new AbortController();
    const stream = watchEvents(client, { signal: controller.signal });
    const next = stream.next();
    controller.abort();
    await expect(next).resolves.toEqual({ done: true, value: undefined });
  });
});
