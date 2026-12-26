import { describe, expect, it } from "vitest";
import { scalePatch, scaleSupport } from "./scale";
import type { JsonSchema } from "./schema";
import type { KindTemplate } from "./useKindTemplate";

const deployment =
  "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: web\n  namespace: default\nspec:\n  replicas: 2\n";

const loaded = (schema: JsonSchema): KindTemplate => ({ state: "loaded", schema });

describe("scaleSupport", () => {
  it("follows spec.replicas of the schema the cluster returned, whatever the kind and version are", () => {
    const withReplicas = { properties: { spec: { properties: { replicas: { type: "integer" } } } } };
    expect(scaleSupport(loaded(withReplicas))).toEqual({ ok: true });
  });

  it.each<[string, JsonSchema]>([
    ["no spec (ConfigMap)", { properties: { data: { type: "object" } } }],
    ["no replicas (Pod)", { properties: { spec: { properties: { containers: { type: "array" } } } } }],
    ["replicas that is not a number", { properties: { spec: { properties: { replicas: { type: "object" } } } } }],
  ])("refuses a schema with %s and says why", (_, schema) => {
    expect(scaleSupport(loaded(schema))).toEqual({ ok: false, reason: "この種類には spec.replicas がありません。" });
  });

  it("waits for the schema, and does not refuse when it could not be read", () => {
    expect(scaleSupport({ state: "loading" }).ok).toBe(false);
    expect(scaleSupport({ state: "error", failure: { text: "x", detail: "" } })).toEqual({
      ok: true,
      note: "項目の説明を読めなかったので、この種類に spec.replicas があるかは分かりません。",
    });
  });
});

describe("scalePatch", () => {
  it("keeps only what picks the object and the new replicas", () => {
    expect(scalePatch(deployment, 5)).toEqual({
      ok: true,
      patch: JSON.stringify({
        apiVersion: "apps/v1",
        kind: "Deployment",
        metadata: { name: "web", namespace: "default" },
        spec: { replicas: 5 },
      }),
    });
  });

  it("leaves out the namespace when the manifest has none, and allows 0", () => {
    const rc = "apiVersion: v1\nkind: ReplicationController\nmetadata:\n  name: old\n";
    const r = scalePatch(rc, 0);
    expect(r.ok && JSON.parse(r.patch)).toEqual({
      apiVersion: "v1",
      kind: "ReplicationController",
      metadata: { name: "old" },
      spec: { replicas: 0 },
    });
  });

  it.each([-1, 1.5, Number.NaN])("refuses replicas %s", (n) => {
    expect(scalePatch(deployment, n)).toEqual({ ok: false, message: "replicas は 0 以上の整数にしてください。" });
  });

  it("refuses a manifest it cannot read or that does not name the object", () => {
    expect(scalePatch("kind: [", 1).ok).toBe(false);
    expect(scalePatch("apiVersion: apps/v1\nkind: Deployment\n", 1)).toEqual({
      ok: false,
      message: "マニフェストに apiVersion、kind、metadata.name が要ります。",
    });
  });
});
