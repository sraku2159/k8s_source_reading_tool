// ブラウザのテストで使う、フェイクのバックエンドの応答（データの送信のページで使う種類の一覧、テンプレート、スキーマ）。
// 値は固定で、テスト（e2e/tests）はこの値を前提に確かめる。
import type { MessageInitShape } from "@bufbuild/protobuf";
import type { ServiceImpl } from "@connectrpc/connect";
import type { FieldSchemaSchema, ObjectService } from "../../src/gen/ui/v1/ui_pb";

type FieldSchemaInit = MessageInitShape<typeof FieldSchemaSchema>;

/** 種類の一覧に出す、ただ1つの種類。 */
const podKind = { group: "", version: "v1", kind: "Pod" };

/** Pod のテンプレート。spec の最後の行にカーソルを置いて、フィールドを足す。 */
const podTemplate = [
  "apiVersion: v1",
  "kind: Pod",
  "metadata:",
  "  name: example",
  "spec:",
  "  restartPolicy: Always",
  "",
].join("\n");

/** Pod のフィールドのツリー。説明はホバーに、選択肢は補完に出る。 */
const podSchema: FieldSchemaInit = {
  type: "object",
  fields: [
    { name: "apiVersion", type: "string", description: "APIVersion defines the versioned schema.", required: true },
    {
      name: "kind",
      type: "string",
      description: "Kind is a string value representing the REST resource.",
      required: true,
    },
    {
      name: "metadata",
      type: "object",
      description: "Standard object's metadata.",
      fields: [{ name: "name", type: "string", description: "Name must be unique within a namespace." }],
    },
    {
      name: "spec",
      type: "object",
      description: "Specification of the desired behavior of the pod.",
      fields: [
        {
          name: "restartPolicy",
          type: "string",
          description: "Restart policy for all containers within the pod.",
          enum: ["Always", "OnFailure", "Never"],
        },
        { name: "nodeName", type: "string", description: "NodeName indicates in which node this pod is scheduled." },
        {
          name: "preemptionPolicy",
          type: "string",
          description: "PreemptionPolicy is the Policy for preempting pods with lower priority.",
          enum: ["PreemptLowerPriority", "Never"],
        },
      ],
    },
  ],
};

/** 種類の一覧とテンプレートを返すフェイクの ObjectService。送信は受け付けない（このテストでは送らない）。 */
export const fakeObjects: Partial<ServiceImpl<typeof ObjectService>> = {
  listKinds: () => ({ kinds: [podKind] }),
  describeKinds: () => ({
    descriptions: [{ kind: podKind, description: "Pod is a collection of containers that can run on a host." }],
  }),
  getKind: () => ({ template: podTemplate, schema: podSchema }),
};
