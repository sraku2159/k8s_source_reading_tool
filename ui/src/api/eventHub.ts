import type { EventsDropped, UIEvent } from "../gen/ui/v1/ui_pb";
import type { EventClient } from "./client";
import { decodeEventData, isEventKind, type EventData, type EventKind } from "./eventData";
import { watchEvents, type WatchOptions } from "./events";

/** 種類 K のイベントを受け取る関数。data は読んだあとの型、event は元のイベント。 */
export type EventHandler<K extends EventKind> = (data: EventData<K>, event: UIEvent) => void;

/**
 * イベントのストリームを1本だけ張り、種類ごとの購読者に配る。ブラウザのタブに1つだけ作る
 * （HTTP/1.1 の同時の接続の数の上限のため。api/ui/v1 の EventService）。
 */
export interface EventHub {
  /** 種類 kind のイベントを購読する。戻り値を呼ぶと購読をやめる。 */
  subscribe<K extends EventKind>(kind: K, handler: EventHandler<K>): () => void;
  /** 続きから送るべきイベントが欠けたことを購読する。受けた側は状態を取り直す（GetStatus など）。 */
  onDropped(handler: (dropped: EventsDropped) => void): () => void;
  /**
   * ストリームを読み、購読者に配る。signal で中断すると終わる。前の run がまだ終わっていなければ、終わるのを
   * 待ってから読み始めるので、ストリームが同時に2本になることはない（React の StrictMode で、中断した直後に
   * もう一度呼ばれるときのため）。
   */
  run(signal: AbortSignal): Promise<void>;
}

export interface EventHubOptions {
  /** data を読めなかったときと、購読者が投げたときに呼ぶ。デフォルトは console.error。 */
  onError?: (error: Error, event: UIEvent) => void;
  /** ストリームの読み方（テストで待ちを短くする）。 */
  watch?: Pick<WatchOptions, "heartbeatTimeoutMs" | "retryDelayMs">;
}

const defaultOnError = (error: Error, event: UIEvent) => console.error(`event ${event.id} (${event.kind}):`, error);

/** client のストリームを配る EventHub を返す。購読者の集まりは、返した EventHub の中にだけ持つ。 */
export function createEventHub(client: EventClient, options: EventHubOptions = {}): EventHub {
  const onError = options.onError ?? defaultOnError;
  const handlers = new Map<EventKind, Set<(event: UIEvent) => void>>();
  const droppedHandlers = new Set<(dropped: EventsDropped) => void>();
  let previous: Promise<void> = Promise.resolve();

  const dispatch = (event: UIEvent) => {
    if (!isEventKind(event.kind)) {
      return;
    }
    // 購読者ごとに読み直さないよう、読むのは1回だけにする。
    for (const handler of handlers.get(event.kind) ?? []) {
      try {
        handler(event);
      } catch (err) {
        onError(err instanceof Error ? err : new Error(String(err)), event);
      }
    }
  };

  return {
    subscribe<K extends EventKind>(kind: K, handler: EventHandler<K>) {
      const wrapped = (event: UIEvent) => {
        const decoded = decodeEventData(kind, event.data);
        if (decoded.ok) {
          handler(decoded.value, event);
        } else {
          onError(decoded.error, event);
        }
      };
      const set = handlers.get(kind) ?? new Set();
      set.add(wrapped);
      handlers.set(kind, set);
      return () => {
        set.delete(wrapped);
      };
    },
    onDropped(handler) {
      droppedHandlers.add(handler);
      return () => {
        droppedHandlers.delete(handler);
      };
    },
    run(signal) {
      const wait = previous;
      const current = (async () => {
        await wait;
        if (signal.aborted) {
          return;
        }
        const onDropped = (dropped: EventsDropped) => droppedHandlers.forEach((h) => h(dropped));
        for await (const event of watchEvents(client, { ...options.watch, signal, onDropped })) {
          dispatch(event);
        }
      })();
      previous = current.catch(() => {});
      return current;
    },
  };
}
