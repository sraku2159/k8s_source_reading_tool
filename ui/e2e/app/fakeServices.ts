// ブラウザのテストで使う、覚えておく偽のバックエンド。ページを開いているあいだ、足した・外したものを覚え、
// 一覧に返す。値は固定で、テスト（e2e/tests）はこの値を前提に確かめる。ページを読み込み直すと最初に戻る。
import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import type {
  BreakpointSchema,
  DetailedFunctionSchema,
  ListedProbeSchema,
  SnapshotSchema,
} from "../../src/gen/ui/v1/ui_pb";
import type { FakeServices } from "../../src/testing/fakeApi";
import { fakeObjects } from "./fakeBackend";

type ListedProbeInit = MessageInitShape<typeof ListedProbeSchema>;
type BreakpointInit = MessageInitShape<typeof BreakpointSchema>;
type DetailedInit = MessageInitShape<typeof DetailedFunctionSchema>;
type SnapshotInit = MessageInitShape<typeof SnapshotSchema>;

export const kcm = "kube-controller-manager";
export const syncDeployment = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment";
export const syncReplicaSet = "k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet";

/** 全体図に出すコンポーネント。 */
export const componentNames = ["etcd", "kube-apiserver", kcm, "kube-scheduler"];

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

/** 覚えておく偽のバックエンドを作る。 */
export function fakeServices(): FakeServices {
  const probes = builtinProbes();
  let added: ListedProbeInit[] = [];
  let detailed: DetailedInit[] = [];
  let breakpoints: BreakpointInit[] = [];
  let nextBreakpoint = 1;
  let snapshots: SnapshotInit[] = [];
  let nextSnapshot = 1;
  const rebuilds: string[] = [];

  const builtinOf = (id: string) => probes.find((p) => p.definition?.id === id);

  return {
    objects: fakeObjects,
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
      listDetailedFunctions: () => ({ functions: detailed, minDepth: 1, maxDepth: 5 }),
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
