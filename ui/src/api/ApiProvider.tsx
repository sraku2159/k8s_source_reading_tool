import type { Transport } from "@connectrpc/connect";
import { createContext, use, useEffect, useEffectEvent, useMemo, type ReactNode } from "react";
import type { EventsDropped } from "../gen/ui/v1/ui_pb";
import {
  createBreakpointClient,
  createCaptureClient,
  createClusterClient,
  createDetailedFunctionClient,
  createDiskClient,
  createEventClient,
  createFeatureClient,
  createGoalClient,
  createObjectClient,
  createProbeClient,
  createReleaseClient,
  createSnapshotClient,
  createSourceClient,
  createSourceEditClient,
  createToolSettingsClient,
  createTraceClient,
  type BreakpointClient,
  type CaptureClient,
  type ClusterClient,
  type DetailedFunctionClient,
  type DiskClient,
  type FeatureClient,
  type GoalClient,
  type ObjectClient,
  type ProbeClient,
  type ReleaseClient,
  type SnapshotClient,
  type SourceClient,
  type SourceEditClient,
  type ToolSettingsClient,
  type TraceClient,
} from "./client";
import type { EventKind } from "./eventData";
import { createEventHub, type EventHandler, type EventHub, type EventHubOptions } from "./eventHub";

/** ページが使う API。ページはこれを通してだけバックエンドと話す。 */
export interface Api {
  cluster: ClusterClient;
  objects: ObjectClient;
  traces: TraceClient;
  snapshots: SnapshotClient;
  captures: CaptureClient;
  breakpoints: BreakpointClient;
  detailed: DetailedFunctionClient;
  probes: ProbeClient;
  features: FeatureClient;
  releases: ReleaseClient;
  disk: DiskClient;
  toolSettings: ToolSettingsClient;
  sources: SourceClient;
  sourceEdits: SourceEditClient;
  goals: GoalClient;
  events: EventHub;
}

const ApiContext = createContext<Api | null>(null);

export interface ApiProviderProps {
  /** バックエンドへの通り道。本物は createApiTransport、テストではフェイクのサーバー。 */
  transport: Transport;
  hubOptions?: EventHubOptions;
  children: ReactNode;
}

/** API のクライアントを子に渡し、イベントのストリームをこの部品のあいだだけ1本張る。 */
export function ApiProvider({ transport, hubOptions, children }: ApiProviderProps) {
  const api = useMemo<Api>(
    () => ({
      cluster: createClusterClient(transport),
      objects: createObjectClient(transport),
      traces: createTraceClient(transport),
      snapshots: createSnapshotClient(transport),
      captures: createCaptureClient(transport),
      breakpoints: createBreakpointClient(transport),
      detailed: createDetailedFunctionClient(transport),
      probes: createProbeClient(transport),
      features: createFeatureClient(transport),
      releases: createReleaseClient(transport),
      disk: createDiskClient(transport),
      toolSettings: createToolSettingsClient(transport),
      sources: createSourceClient(transport),
      sourceEdits: createSourceEditClient(transport),
      goals: createGoalClient(transport),
      events: createEventHub(createEventClient(transport), hubOptions),
    }),
    [transport, hubOptions],
  );
  useEffect(() => {
    const controller = new AbortController();
    void api.events.run(controller.signal);
    return () => controller.abort();
  }, [api]);
  return <ApiContext value={api}>{children}</ApiContext>;
}

/** ApiProvider が渡した API を返す。ApiProvider の外で呼ぶと投げる。 */
export function useApi(): Api {
  const api = use(ApiContext);
  if (api === null) {
    throw new Error("useApi must be used inside <ApiProvider>");
  }
  return api;
}

/** 種類 kind のイベントを、部品が表示されているあいだ購読する。 */
export function useEvents<K extends EventKind>(kind: K, handler: EventHandler<K>): void {
  const { events } = useApi();
  const onEvent = useEffectEvent(handler);
  useEffect(() => events.subscribe(kind, (data, event) => onEvent(data, event)), [events, kind]);
}

/** イベントが欠けたことを、部品が表示されているあいだ購読する。受けたら状態を取り直す。 */
export function useDropped(handler: (dropped: EventsDropped) => void): void {
  const { events } = useApi();
  const onDropped = useEffectEvent(handler);
  useEffect(() => events.onDropped((d) => onDropped(d)), [events]);
}
