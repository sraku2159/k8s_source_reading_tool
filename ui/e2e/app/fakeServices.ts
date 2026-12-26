// ブラウザのテストで使う、覚えておくフェイクのバックエンド。ページを開いているあいだ、足した・外したものを覚え、
// 一覧に返す。値は固定で、テスト（e2e/tests）はこの値を前提に確かめる。ページを読み込み直すと最初に戻る。
import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  OverheadMeasurementState,
  type BreakpointSchema,
  type DetailedFunctionSchema,
  type ListedProbeSchema,
  type SnapshotSchema,
} from "../../src/gen/ui/v1/ui_pb";
import type { FakeServices } from "../../src/testing/fakeApi";
import { createGoalCatalog } from "../../src/testing/fakeGoals";
import { fakeObjects } from "./fakeBackend";
import { fakeReadSources, readStepValues, readTrace } from "./fakeRead";

type ListedProbeInit = MessageInitShape<typeof ListedProbeSchema>;
type BreakpointInit = MessageInitShape<typeof BreakpointSchema>;
type DetailedInit = MessageInitShape<typeof DetailedFunctionSchema>;
type SnapshotInit = MessageInitShape<typeof SnapshotSchema>;

export const kcm = "kube-controller-manager";
export const syncDeployment = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment";
export const syncReplicaSet = "k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet";

/** 全体図に出すコンポーネント。 */
const componentNames = ["etcd", "kube-apiserver", kcm, "kube-scheduler"];

/** 組み込みの観測する箇所（kube-controller-manager の2つ）。 */
function builtinProbes(): ListedProbeInit[] {
  return [
    {
      definition: {
        id: "kcm-deployment-sync",
        component: kcm,
        function: syncDeployment,
        stepKind: "controller-sync",
        extract: [{ name: "key", expr: "key" }],
      },
    },
    {
      definition: {
        id: "kcm-replicaset-sync",
        component: kcm,
        function: syncReplicaSet,
        stepKind: "controller-sync",
        extract: [{ name: "key", expr: "key" }],
      },
    },
  ];
}

/** オーバーヘッドを測ったトレースの ID。測り始めてから2回目の状態の読み取りで、測り終えたことにする。 */
export const overheadTraceId = "t-overhead";

/** Duration の初期値（ミリ秒から）。 */
const ms = (n: number) => ({ seconds: BigInt(Math.trunc(n / 1000)), nanos: (n % 1000) * 1_000_000 });

/** マニフェストの metadata.name（字下げした name: の最初のもの）。 */
const manifestName = (manifest: string) => /^\s+name:\s*(\S+)/m.exec(manifest)?.[1] ?? "";

/** 覚えておくフェイクのバックエンドを作る。 */
export function fakeServices(): FakeServices {
  const probes = builtinProbes();
  let added: ListedProbeInit[] = [];
  let detailed: DetailedInit[] = [];
  let breakpoints: BreakpointInit[] = [];
  let nextBreakpoint = 1;
  let snapshots: SnapshotInit[] = [];
  let nextSnapshot = 1;
  const rebuilds: string[] = [];
  let measurement: { name: string; runs: number; reads: number } | undefined;

  const builtinOf = (id: string) => probes.find((p) => p.definition?.id === id);

  return {
    goals: createGoalCatalog([
      {
        id: "g1",
        title: "Deployment の replicas を変えると、だれが Pod を増やすか",
        object: "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: web\nspec:\n  replicas: 3\n",
        subgoals: [
          { title: "kube-apiserver が受け取る", done: true },
          { title: "controller が気づく", done: false },
        ],
        updatedAt: { seconds: 1_782_000_000n },
      },
    ]).service,
    objects: fakeObjects,
    traces: {
      getRecording: () => ({ recording: false }),
      getStepValues: (req) => readStepValues(req.traceId),
      measureOverhead: (req) => {
        const runs = req.runs === 0 ? 15 : req.runs;
        measurement = { name: manifestName(req.manifest), runs, reads: 0 };
        return { runs };
      },
      getOverheadMeasurement: () => {
        if (!measurement) {
          return { state: OverheadMeasurementState.IDLE };
        }
        measurement.reads++;
        const { name, runs } = measurement;
        return measurement.reads < 2
          ? { state: OverheadMeasurementState.RUNNING, name, runs }
          : { state: OverheadMeasurementState.SUCCEEDED, name, runs, traceId: overheadTraceId };
      },
      getTrace: (req) => {
        const read = readTrace(req.id);
        if (read) {
          return read;
        }
        if (req.id !== overheadTraceId || !measurement) {
          throw new ConnectError(`trace ${req.id} not found`, Code.NotFound);
        }
        const runs = Array.from({ length: measurement.runs }, (_, i) => ({
          withTracing: ms(1500 + i * 10),
          withoutTracing: ms(1200),
        }));
        return {
          trace: {
            id: overheadTraceId,
            header: { startedAt: { seconds: 1_800_000_000n } },
            result: {
              finishedAt: { seconds: 1_800_000_060n },
              overhead: { withTracing: ms(1500), withoutTracing: ms(1200), runs },
            },
            overheadSummary: {
              median: ms(300),
              q1: ms(250),
              q3: ms(400),
              medianLow: ms(200),
              medianHigh: ms(450),
              hasMedianRange: measurement.runs >= 6,
            },
          },
        };
      },
    },
    sources: fakeReadSources,
    cluster: {
      listComponents: () => ({
        components: [
          { name: "etcd" },
          { name: "kube-apiserver", dependsOn: ["etcd"], connections: [{ to: "etcd" }] },
          { name: kcm, dependsOn: ["kube-apiserver"], connections: [{ to: "kube-apiserver", label: "watch" }] },
          {
            name: "kube-scheduler",
            dependsOn: ["kube-apiserver"],
            connections: [{ to: "kube-apiserver", label: "watch" }],
          },
        ],
      }),
      getStatus: () => ({
        components: componentNames.map((component) => ({ component, state: "running", process: "running" })),
      }),
      getComponentSettings: () => ({
        running: true,
        flags: [
          {
            name: "v",
            type: "Level",
            default: "0",
            description: "number for the log level verbosity",
            section: "Logs flags",
            value: "2",
            loaded: "2",
          },
          {
            name: "address",
            type: "string",
            default: "0.0.0.0",
            description: "The IP address on which to listen.",
            section: "Generic flags",
            loaded: "0.0.0.0",
          },
        ],
        featureGates: [
          { name: "AllAlpha", default: false, stage: "alpha" },
          { name: "LegacyThing", default: true, stage: "ga", lockToDefault: true, loaded: true },
        ],
      }),
      rebuildComponent: (req) => {
        rebuilds.push(req.component);
        return {};
      },
    },
    probes: {
      listProbes: (req) => {
        if (req.component !== kcm) {
          throw new ConnectError(`component ${req.component} is not built`, Code.FailedPrecondition);
        }
        return { probes: [...probes, ...added] };
      },
      setProbe: (req) => {
        const d = req.definition;
        if (!d?.id || !d.function) {
          throw new ConnectError("id and function are required", Code.InvalidArgument);
        }
        added = [...added.filter((p) => p.definition?.id !== d.id), { definition: d, added: true }];
        return { change: {} };
      },
      removeProbe: (req) => {
        const builtin = builtinOf(req.id);
        if (builtin) {
          builtin.removed = true;
        } else {
          added = added.filter((p) => p.definition?.id !== req.id);
        }
        return { change: {} };
      },
      restoreProbe: (req) => {
        const builtin = builtinOf(req.id);
        if (builtin) {
          builtin.removed = false;
        }
        return { change: {} };
      },
    },
    detailed: {
      listDetailedFunctions: () => ({ functions: detailed, defaultLimit: 3, maxLimit: 20 }),
      setDetailedFunction: (req) => {
        const f = req.function;
        if (!f) {
          throw new ConnectError("function is required", Code.InvalidArgument);
        }
        detailed = [...detailed.filter((g) => g.component !== f.component || g.function !== f.function), f];
        return { function: f };
      },
      removeDetailedFunction: (req) => {
        detailed = detailed.filter((g) => g.component !== req.component || g.function !== req.function);
        return {};
      },
    },
    breakpoints: {
      listBreakpoints: () => ({ breakpoints }),
      setBreakpoint: (req) => {
        const bp: BreakpointInit = { id: `b${nextBreakpoint++}`, component: req.component, location: req.location };
        breakpoints = [...breakpoints, bp];
        return { breakpoint: bp };
      },
      clearBreakpoint: (req) => {
        breakpoints = breakpoints.filter((b) => b.id !== req.id);
        return {};
      },
    },
    snapshots: {
      listSnapshots: () => ({ snapshots }),
      takeSnapshot: () => {
        const n = nextSnapshot++;
        const taken: SnapshotInit = {
          id: `s${n}`,
          takenAt: { seconds: BigInt(1_765_000_000 + n * 60) },
          paused: { seconds: 0n, nanos: 85_000_000 },
          dumps: [
            { component: "etcd", pid: 12n, size: 2n * 1024n ** 3n, diskUsage: 300n * 1024n ** 2n },
            { component: "kube-apiserver", pid: 34n, size: 1024n ** 3n, diskUsage: 200n * 1024n ** 2n },
          ],
        };
        snapshots = [taken, ...snapshots];
        return { snapshot: taken, traceId: "" };
      },
      deleteSnapshot: (req) => {
        snapshots = snapshots.filter((s) => s.id !== req.id);
        return {};
      },
    },
  };
}
