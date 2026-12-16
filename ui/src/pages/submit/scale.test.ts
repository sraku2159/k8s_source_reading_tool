import { describe, expect, it } from "vitest";
import { canScale, scalePatch } from "./scale";

const deployment =
  "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: web\n  namespace: default\nspec:\n  replicas: 2\n";

describe("canScale", () => {
  it.each([
    [{ group: "apps", version: "v1", kind: "Deployment" }, true],
    [{ group: "apps", version: "v1", kind: "StatefulSet" }, true],
    [{ group: "", version: "v1", kind: "ReplicationController" }, true],
    [{ group: "", version: "v1", kind: "Pod" }, false],
    [{ group: "", version: "v1", kind: "ConfigMap" }, false],
  ])("%o is %s", (kind, want) => {
    expect(canScale(kind)).toBe(want);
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
