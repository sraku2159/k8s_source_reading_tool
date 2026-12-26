import { fromJsonString, type DescMessage, type MessageShape } from "@bufbuild/protobuf";
import {
  BreakpointContinuedSchema,
  BreakpointSchema,
  BreakpointStoppedSchema,
  ClusterProgressSchema,
  ComponentStateSchema,
  CurrentPositionSchema,
  TraceLossSchema,
  TraceStepSchema,
} from "../gen/ui/v1/ui_pb";

/**
 * イベントの種類ごとの data の形（api/ui/v1 の UIEvent.data。.proto のメッセージを protojson で表したもの）。
 * 種類を足すときは、.proto にメッセージを足し、ここに1行足す。
 */
export const eventSchemas = {
  "component-state": ComponentStateSchema,
  "cluster-progress": ClusterProgressSchema,
  "trace-step": TraceStepSchema,
  "trace-loss": TraceLossSchema,
  "current-position": CurrentPositionSchema,
  "breakpoint-stopped": BreakpointStoppedSchema,
  "breakpoint-continued": BreakpointContinuedSchema,
  "breakpoint-changed": BreakpointSchema,
} as const satisfies Record<string, DescMessage>;

/** UI が読める種類のイベント。 */
export type EventKind = keyof typeof eventSchemas;

/** 種類ごとの data を生成した型にしたもの。 */
export type EventData<K extends EventKind> = MessageShape<(typeof eventSchemas)[K]>;

/** data を読んだ結果。読めなかったときはエラーを返す（例外を投げない）。 */
export type Decoded<K extends EventKind> = { ok: true; value: EventData<K> } | { ok: false; error: Error };

/** kind が UI の読める種類かを返す。 */
export function isEventKind(kind: string): kind is EventKind {
  return Object.hasOwn(eventSchemas, kind);
}

/**
 * イベントの data（JSON）を、種類に対応する生成した型に直す。知らない項目は読み飛ばす
 * （バックエンドが項目を足しても、古い UI が読めるように）。
 */
export function decodeEventData<K extends EventKind>(kind: K, data: string): Decoded<K> {
  try {
    const value = fromJsonString(eventSchemas[kind], data, { ignoreUnknownFields: true }) as EventData<K>;
    return { ok: true, value };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err : new Error(String(err)) };
  }
}
