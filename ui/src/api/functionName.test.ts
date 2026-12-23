import { describe, expect, it } from "vitest";
import { shortFunction } from "./functionName";

describe("shortFunction", () => {
  it.each([
    [
      "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
      "deployment.(*DeploymentController).syncDeployment",
    ],
    ["runtime.goexit", "runtime.goexit"],
    ["k8s.io/utils/x.Map[go.shape.struct { a/b.c }].Get", "x.Map[go.shape.struct { a/b.c }].Get"],
    ["", ""],
  ])("%s -> %s", (fn, want) => {
    expect(shortFunction(fn)).toBe(want);
  });
});
