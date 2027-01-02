import { describe, expect, it } from "vitest";
import { functionLine } from "./functionLine";

const source = [
  "package deployment",
  "",
  "// func New is described here.",
  "func New(ctx context.Context) *Controller {",
  "func (c *Controller) New() {",
  "func (Controller) Name() string {",
  "func (q *queue[T]) Add(item T) {",
  "func Map[K comparable, V any](m map[K]V) {",
  "func NewController() {",
];
const line = (fn: string, path = "pkg/controller/deployment/deployment_controller.go") =>
  functionLine(source, path, fn);
const pkg = "k8s.io/kubernetes/pkg/controller/deployment";

describe("functionLine", () => {
  it.each([
    [`${pkg}.New`, 4],
    [`${pkg}.(*Controller).New`, 5],
    [`${pkg}.Controller.Name`, 6],
    [`${pkg}.(*queue[go.shape.string]).Add`, 7],
    [`${pkg}.Map[go.shape.string,go.shape.int]`, 8],
  ])("finds the declaration of %s", (fn, want) => {
    expect(line(fn)).toBe(want);
  });

  it.each([
    ["a closure", `${pkg}.New.func1`],
    ["a function that is not in the file", `${pkg}.Missing`],
    ["a function of another package", "k8s.io/kubernetes/pkg/controller/replicaset.New"],
    ["a package whose path only ends with the same letters", "example.com/xpkg/controller/deployment.New"],
  ])("finds nothing for %s", (_, fn) => {
    expect(line(fn)).toBeUndefined();
  });

  it("knows the directories of the staging modules and of etcd", () => {
    expect(line("k8s.io/client-go/tools/cache.New", "staging/src/k8s.io/client-go/tools/cache/store.go")).toBe(4);
    expect(line("go.etcd.io/etcd/server/v3/etcdserver.New", "server/etcdserver/server.go")).toBe(4);
  });
});
