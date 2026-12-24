import { describe, expect, it } from "vitest";
import { functionParts, shortFunction } from "./functionName";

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

describe("functionParts", () => {
  it.each([
    ["deployment.(*DeploymentController).syncDeployment", "deployment.(*DeploymentController)", "syncDeployment"],
    ["workqueue.(*Typed[...]).Get", "workqueue.(*Typed[...])", "Get"],
    ["runtime.goexit", "runtime", "goexit"],
    ["wait.JitterUntil.func1", "wait", "JitterUntil.func1"],
    ["（名前の分からない関数）", "", "（名前の分からない関数）"],
  ])("splits %s", (short, owner, name) => {
    expect(functionParts(short)).toEqual({ owner, name });
  });
});
