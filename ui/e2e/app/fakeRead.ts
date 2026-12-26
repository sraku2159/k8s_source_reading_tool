// 読む画面（/traces/:traceId/read/:stepId）のブラウザのテストで使う、フェイクのトレース、変数、ソース。
// テスト（e2e/tests/read.e2e.ts）は、ここの値（トレースの id、ファイルのパスと行、変数の名前）を前提に確かめる。
import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import type { StepValuesSchema } from "../../src/gen/trace/v1/trace_pb";
import type { TraceSchema } from "../../src/gen/ui/v1/ui_pb";
import type { FakeServices } from "../../src/testing/fakeApi";

/** 読む画面のテストのトレース。 */
export const readTraceId = "t-read";

/** 真ん中に出すステップのいちばん上のフレームのファイルと行。 */
const stepFile = "pkg/controller/deployment/deployment_controller.go";
const stepLine = 150;

/**
 * 定義をたどる先。真ん中のファイルの nextHop の定義は sync.go の 40 行目、sync.go の nextHop の定義は
 * controller_utils.go の 20 行目にあることにする。
 */
const definitionOf: Readonly<Record<string, { path: string; line: number }>> = {
  [stepFile]: { path: "pkg/controller/deployment/sync.go", line: 40 },
  "pkg/controller/deployment/sync.go": { path: "pkg/controller/controller_utils.go", line: 20 },
  "pkg/controller/controller_utils.go": { path: "pkg/controller/controller_utils.go", line: 20 },
};

/** それぞれのファイルで、開く行（真ん中に出す行）。 */
const openedLine: Readonly<Record<string, number>> = {
  [stepFile]: stepLine,
  "pkg/controller/deployment/sync.go": 40,
  "pkg/controller/controller_utils.go": 20,
};

/** 折り返しを確かめる長い行。真ん中のエディタの幅より十分に長くする。 */
const longLine = `\tif err := dc.syncHandler(ctx, key); err != nil { return fmt.Errorf("${"the step page opens this long line in the middle and wraps it when asked ".repeat(5)}%q: %w", key, err) }`;

/**
 * path のフェイクのソース（300 行）。開く行の2行下に、Cmd か Ctrl を押しながらクリックする識別子 nextHop だけの行を置く。
 * 真ん中のファイルは、開く行を長い行にする。
 */
function sourceOf(path: string): string {
  const pkg = path.split("/").at(-2) ?? "main";
  const opened = openedLine[path] ?? 1;
  const lines = Array.from({ length: 300 }, (_, i) => `// ${i + 1} 行目`);
  lines[0] = `package ${pkg}`;
  lines[opened - 1] = path === stepFile ? longLine : "func nextHop() string {";
  lines[opened + 1] = "\treturn nextHop";
  return lines.join("\n");
}

const trace: MessageInitShape<typeof TraceSchema> = {
  id: readTraceId,
  steps: [
    { id: "s1", component: "kube-apiserver", function: "createHandler" },
    {
      id: "s2",
      component: "kube-controller-manager",
      function: "syncDeployment",
      stack: [
        {
          function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
          file: stepFile,
          line: BigInt(stepLine),
        },
        { function: "runtime.goexit", file: "/usr/local/go/src/runtime/asm_arm64.s", line: 1223n },
      ],
    },
    { id: "s3", component: "kube-scheduler", function: "schedulePod" },
  ],
  result: { finishedAt: { seconds: 1_800_000_060n } },
};

/** いちばん上のフレームの引数とローカル変数。dc はポインタで、開閉のボタンでポインタの先の構造体とそのフィールドまで開ける。 */
const values: MessageInitShape<typeof StepValuesSchema> = {
  frames: [
    {
      args: [
        {
          name: "dc",
          type: "*k8s.io/kubernetes/pkg/controller/deployment.DeploymentController",
          text: "*k8s.io/kubernetes/pkg/controller/deployment.DeploymentController {...}",
          children: [
            {
              type: "k8s.io/kubernetes/pkg/controller/deployment.DeploymentController",
              text: "k8s.io/kubernetes/pkg/controller/deployment.DeploymentController {...}",
              children: [{ name: "workers", type: "int", text: "5" }],
            },
          ],
        },
        { name: "key", type: "string", text: '"default/web"' },
      ],
      locals: [{ name: "namespace", type: "string", text: '"default"' }],
    },
    {},
  ],
};

/** 読む画面のトレースを返す getTrace。ほかの id は undefined を返し、呼ぶ側に任せる。 */
export function readTrace(id: string): { trace: MessageInitShape<typeof TraceSchema> } | undefined {
  return id === readTraceId ? { trace } : undefined;
}

/** 読む画面のトレースのステップの変数。 */
export function readStepValues(traceId: string): { values: MessageInitShape<typeof StepValuesSchema> } {
  if (traceId !== readTraceId) {
    throw new ConnectError(`trace ${traceId} has no values`, Code.NotFound);
  }
  return { values };
}

/** 読む画面のソースと、定義を探すフェイクの RPC。 */
export const fakeReadSources: NonNullable<FakeServices["sources"]> = {
  openSource: (req) => ({
    component: req.component,
    path: req.file,
    line: req.line,
    content: sourceOf(req.file),
    commit: "0123456789abcdef0123456789abcdef01234567",
  }),
  findDefinition: (req) => {
    const to = definitionOf[req.position?.path ?? ""];
    return to ? { links: [{ position: { path: to.path, line: BigInt(to.line), column: 6n } }] } : { links: [] };
  },
};
