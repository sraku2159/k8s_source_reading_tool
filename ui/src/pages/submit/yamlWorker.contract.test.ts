// @vitest-environment node
// yaml.worker（monaco-yaml）が、monaco-editor 0.58 の worker の手順（初めのメッセージ "ignore"、createData、
// それから $initialize などの要求）で動き、スキーマの説明と補完を返すことを確かめる（#288）。ブラウザの代わりに、
// worker の大域（self.onmessage と postMessage）をこのプロセスの中に作り、Monaco の WebWorkerClient でつなぐ。
import { describe, expect, it } from "vitest";
import { schemaUri } from "./schemaUri";

type Listener = (msg: unknown) => void;

/** worker のグローバルスコープを作り、yaml.worker を読み、メインスレッドの側からメッセージを送る関数を返す。 */
async function startYamlWorker(createData: unknown) {
  const toMain: Listener[] = [];
  const scope = globalThis as unknown as {
    self: unknown;
    postMessage: (msg: unknown) => void;
    onmessage: ((e: { data: unknown }) => void) | null;
  };
  scope.self = globalThis;
  // postMessage は読んだあとに置く（読むときにあると、Monaco が window の postMessage で非同期の処理を回そうとする）。
  await import("./yaml.worker");
  scope.postMessage = (msg) => queueMicrotask(() => toMain.forEach((l) => l(msg)));
  const toWorker = (msg: unknown) => queueMicrotask(() => scope.onmessage?.({ data: msg }));
  // legacyWorker.ts と同じ順に送る。
  toWorker("ignore");
  toWorker(createData);
  const { WebWorkerClient } = await import("monaco-editor/base/common/worker/webWorker");
  const disposable = { dispose: () => undefined };
  const client = new WebWorkerClient({
    getId: () => 1,
    postMessage: (msg: unknown) => toWorker(msg),
    onMessage: (l: Listener) => (toMain.push(l), disposable),
    onError: () => disposable,
    dispose: () => undefined,
  });
  return client.proxy as unknown as {
    $acceptNewModel: (data: unknown) => Promise<void>;
    $fmr: (method: string, args: unknown[]) => Promise<unknown>;
  };
}

const uri = "inmemory://kaidoku/submit-manifest.yaml";
const schema = {
  type: "object",
  properties: {
    kind: { type: "string", description: "Kind is a string value representing the REST resource." },
    spec: {
      type: "object",
      properties: {
        restartPolicy: { type: "string", description: "Restart policy.", enum: ["Always", "OnFailure", "Never"] },
        nodeName: { type: "string", description: "NodeName." },
      },
    },
  },
};

describe("yaml.worker with the worker protocol of monaco-editor 0.58", () => {
  it("answers hovers and completions from the schema", async () => {
    const worker = await startYamlWorker({
      enableSchemaRequest: false,
      completion: true,
      hover: true,
      validate: true,
      isKubernetes: false,
      format: { enable: false },
      // 本物のページと同じく、種類の ID（core group の Pod は /v1/Pod）から URI を作る。
      schemas: [{ uri: schemaUri("/v1/Pod"), fileMatch: ["**/submit-manifest.yaml"], schema }],
    });
    await worker.$acceptNewModel({
      url: uri,
      versionId: 1,
      lines: ["kind: Pod", "spec:", "  restartPolicy: Always", "  "],
      EOL: "\n",
    });
    const hover = await worker.$fmr("doHover", [uri, { line: 0, character: 1 }]);
    expect(JSON.stringify(hover)).toContain("Kind is a string value");
    const completion = (await worker.$fmr("doComplete", [uri, { line: 3, character: 2 }])) as {
      items: { label: string }[];
    };
    expect(completion.items.map((i) => i.label)).toContain("nodeName");
  });
});
