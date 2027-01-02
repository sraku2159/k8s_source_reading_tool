import { create, toJsonString, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport, type HandlerContext, type ServiceImpl, type Transport } from "@connectrpc/connect";
import { eventSchemas, type EventKind } from "../api/eventData";
import {
  BreakpointService,
  CaptureService,
  ClusterService,
  DetailedFunctionService,
  DiskService,
  EventService,
  FeatureService,
  GoalService,
  ObjectService,
  ProbeService,
  SnapshotService,
  SourceEditService,
  SourceService,
  TraceService,
  UIEventSchema,
  WatchEventsResponseSchema,
  type WatchEventsRequest,
  type WatchEventsResponse,
} from "../gen/ui/v1/ui_pb";
import { ReleaseService } from "../gen/ui/v1/release_pb";
import { ToolSettingsService } from "../gen/ui/v1/settings_pb";

/** フェイクのサーバーの実装。書かなかった RPC は空の応答を返す。 */
export interface FakeServices {
  cluster?: Partial<ServiceImpl<typeof ClusterService>>;
  objects?: Partial<ServiceImpl<typeof ObjectService>>;
  traces?: Partial<ServiceImpl<typeof TraceService>>;
  snapshots?: Partial<ServiceImpl<typeof SnapshotService>>;
  captures?: Partial<ServiceImpl<typeof CaptureService>>;
  breakpoints?: Partial<ServiceImpl<typeof BreakpointService>>;
  detailed?: Partial<ServiceImpl<typeof DetailedFunctionService>>;
  sources?: Partial<ServiceImpl<typeof SourceService>>;
  sourceEdits?: Partial<ServiceImpl<typeof SourceEditService>>;
  probes?: Partial<ServiceImpl<typeof ProbeService>>;
  features?: Partial<ServiceImpl<typeof FeatureService>>;
  releases?: Partial<ServiceImpl<typeof ReleaseService>>;
  disk?: Partial<ServiceImpl<typeof DiskService>>;
  toolSettings?: Partial<ServiceImpl<typeof ToolSettingsService>>;
  goals?: Partial<ServiceImpl<typeof GoalService>>;
  watchEvents?: ServiceImpl<typeof EventService>["watchEvents"];
}

const emptyCluster: ServiceImpl<typeof ClusterService> = {
  getStatus: () => ({}),
  getOperationLog: () => ({}),
  listComponents: () => ({}),
  listSources: () => ({}),
  getComponentSettings: () => ({}),
  rebuildComponent: () => ({}),
  previewStart: () => ({}),
  startCluster: () => ({}),
  stopCluster: () => ({}),
  resetData: () => ({}),
  // 書かなければ、何も流さずにすぐ終える。
  watchLogs: async function* () {},
};

const emptySourceEdits: ServiceImpl<typeof SourceEditService> = {
  saveSourceEdit: () => ({}),
  listSourceEdits: () => ({}),
  getSourceEdit: () => ({}),
};

const emptyObjects: ServiceImpl<typeof ObjectService> = {
  listKinds: () => ({}),
  describeKinds: () => ({}),
  getKind: () => ({}),
  submitObject: () => ({}),
};

const emptyTraces: ServiceImpl<typeof TraceService> = {
  listTraces: () => ({}),
  getTrace: () => ({}),
  getTraceRetention: () => ({}),
  previewTraceDeletion: () => ({}),
  deleteTrace: () => ({}),
  getStepValues: () => ({}),
  startRecording: () => ({}),
  stopRecording: () => ({}),
  getRecording: () => ({}),
  measureOverhead: () => ({}),
  getOverheadMeasurement: () => ({}),
};

const emptyCaptures: ServiceImpl<typeof CaptureService> = {
  listCaptures: () => ({}),
  deleteCapture: () => ({}),
  listCaptureGoroutines: () => ({}),
  getCaptureStack: () => ({}),
  loadCaptureValue: () => ({}),
  estimateCaptureSpace: () => ({}),
};

const emptySnapshots: ServiceImpl<typeof SnapshotService> = {
  takeSnapshot: () => ({}),
  listSnapshots: () => ({}),
  deleteSnapshot: () => ({}),
  listSnapshotGoroutines: () => ({}),
  getSnapshotStack: () => ({}),
  loadSnapshotValue: () => ({}),
};

const emptyDetailed: ServiceImpl<typeof DetailedFunctionService> = {
  listDetailedFunctions: () => ({}),
  setDetailedFunction: () => ({}),
  removeDetailedFunction: () => ({}),
};

const emptyProbes: ServiceImpl<typeof ProbeService> = {
  listProbes: () => ({}),
  setProbe: () => ({}),
  removeProbe: () => ({}),
  restoreProbe: () => ({}),
};

const emptyFeatures: ServiceImpl<typeof FeatureService> = {
  listFeatures: () => ({}),
  getDefinitions: () => ({}),
  reloadDefinitions: () => ({}),
  checkVersionSkew: () => ({}),
};

const emptyReleases: ServiceImpl<typeof ReleaseService> = {
  listReleases: () => ({}),
};

const emptyDisk: ServiceImpl<typeof DiskService> = {
  getDiskUsage: () => ({}),
  getBuildSpace: () => ({}),
  removeDiskVersions: () => ({}),
};

const emptyToolSettings: ServiceImpl<typeof ToolSettingsService> = {
  getToolSettings: () => ({}),
  previewTraceRetention: () => ({}),
  setTraceRetention: () => ({}),
  setGitHubToken: () => ({}),
  deleteGitHubToken: () => ({}),
  checkGitHubToken: () => ({}),
};

const emptySources: ServiceImpl<typeof SourceService> = {
  openSource: () => ({}),
  listSourceDir: () => ({}),
  findDefinition: () => ({}),
  findImplementations: () => ({}),
  findCallers: () => ({}),
  getSourceTokens: () => ({}),
  getLineInfo: () => ({}),
  getLineFeatureGates: () => ({}),
  getLineFunction: () => ({}),
  findKindDefinition: () => ({}),
  findFlagDefinition: () => ({}),
  findNameReferences: () => ({}),
  findNameDocs: () => ({}),
  getDocPage: () => ({}),
};

const emptyBreakpoints: ServiceImpl<typeof BreakpointService> = {
  setBreakpoint: () => ({}),
  clearBreakpoint: () => ({}),
  listBreakpoints: () => ({}),
  getBreakpointStack: () => ({}),
  loadBreakpointValue: () => ({}),
  continueBreakpoint: () => ({}),
};

const emptyGoals: ServiceImpl<typeof GoalService> = {
  createGoal: () => ({}),
  getGoal: () => ({}),
  listGoals: () => ({}),
  updateGoal: () => ({}),
  deleteGoal: () => ({}),
  openGoal: () => ({}),
  leaveGoal: () => ({}),
  getCurrentGoal: () => ({}),
};

const heartbeat = (): WatchEventsResponse =>
  create(WatchEventsResponseSchema, { message: { case: "heartbeat", value: {} } });

const eventResponse = (id: string, kind: string, data: string, time?: Date): WatchEventsResponse =>
  create(WatchEventsResponseSchema, {
    message: {
      case: "event",
      value: create(UIEventSchema, { id, kind, data, time: time === undefined ? undefined : timestampFromDate(time) }),
    },
  });

/** 中断されるまで待つ。 */
function untilAborted(signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal.aborted) {
      resolve();
      return;
    }
    signal.addEventListener("abort", () => resolve(), { once: true });
  });
}

/** Heartbeat を1つ送り、あとは中断されるまで何も送らないストリーム。 */
async function* idleWatch(_req: WatchEventsRequest, ctx: HandlerContext): AsyncIterable<WatchEventsResponse> {
  yield heartbeat();
  await untilAborted(ctx.signal);
}

/** ページのテストとルートの契約テストで使う、フェイクのバックエンドへの通り道。 */
export function createFakeTransport(services: FakeServices = {}): Transport {
  return createRouterTransport(({ service }) => {
    service(ClusterService, { ...emptyCluster, ...services.cluster });
    service(ObjectService, { ...emptyObjects, ...services.objects });
    service(TraceService, { ...emptyTraces, ...services.traces });
    service(SnapshotService, { ...emptySnapshots, ...services.snapshots });
    service(CaptureService, { ...emptyCaptures, ...services.captures });
    service(BreakpointService, { ...emptyBreakpoints, ...services.breakpoints });
    service(DetailedFunctionService, { ...emptyDetailed, ...services.detailed });
    service(SourceService, { ...emptySources, ...services.sources });
    service(SourceEditService, { ...emptySourceEdits, ...services.sourceEdits });
    service(ProbeService, { ...emptyProbes, ...services.probes });
    service(FeatureService, { ...emptyFeatures, ...services.features });
    service(ReleaseService, { ...emptyReleases, ...services.releases });
    service(DiskService, { ...emptyDisk, ...services.disk });
    service(ToolSettingsService, { ...emptyToolSettings, ...services.toolSettings });
    service(GoalService, { ...emptyGoals, ...services.goals });
    service(EventService, { watchEvents: services.watchEvents ?? idleWatch });
  });
}

/**
 * テストから好きなときにイベントを流せるフェイクの EventService。push と drop は、開いているすべてのストリームに送る。
 * opened は今開いているストリームの数（タブに1本だけ張ることを確かめるため）。
 */
export function createEventFeed() {
  const streams = new Set<(res: WatchEventsResponse) => void>();
  let seq = 0;
  const send = (res: WatchEventsResponse) => streams.forEach((s) => s(res));

  async function* watchEvents(_req: WatchEventsRequest, ctx: HandlerContext): AsyncIterable<WatchEventsResponse> {
    const queue: WatchEventsResponse[] = [];
    let wake: (() => void) | undefined;
    const push = (res: WatchEventsResponse) => {
      queue.push(res);
      wake?.();
    };
    streams.add(push);
    try {
      yield heartbeat();
      while (!ctx.signal.aborted) {
        const next = queue.shift();
        if (next) {
          yield next;
          continue;
        }
        await Promise.race([new Promise<void>((r) => (wake = r)), untilAborted(ctx.signal)]);
        wake = undefined;
      }
    } finally {
      streams.delete(push);
    }
  }

  return {
    watchEvents,
    get opened() {
      return streams.size;
    },
    /** 種類 kind のイベントを data で流す。time を渡すと、イベントが起きた時刻をそれにする（渡さなければ時刻なし）。 */
    push<K extends EventKind>(kind: K, data: MessageInitShape<(typeof eventSchemas)[K]>, time?: Date) {
      seq += 1;
      const json = toJsonString(eventSchemas[kind], create(eventSchemas[kind], data as never));
      send(eventResponse(`1-${seq}`, kind, json, time));
    },
    /** 形の決まっていない data のイベントを流す（読めないときの扱いを確かめる）。 */
    pushRaw(kind: string, data: string) {
      seq += 1;
      send(eventResponse(`1-${seq}`, kind, data));
    },
    /** イベントが欠けたことを知らせる。 */
    drop(after: bigint, oldest: bigint) {
      send(create(WatchEventsResponseSchema, { message: { case: "dropped", value: { after, oldest } } }));
    },
  };
}
