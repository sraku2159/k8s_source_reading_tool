import { describe, expect, it } from "vitest";
import { layoutComponents, type Dependent } from "./layout";

const c = (name: string, ...dependsOn: string[]): Dependent => ({ name, dependsOn });

const cells = (components: Dependent[]) =>
  layoutComponents(components).map((cell) => `${cell.name}@${cell.column},${cell.row}`);

describe("layoutComponents", () => {
  it("puts each component one column right of its deepest dependency", () => {
    expect(
      cells([
        c("etcd"),
        c("kube-apiserver", "etcd"),
        c("kube-controller-manager", "kube-apiserver"),
        c("kube-scheduler", "kube-apiserver"),
      ]),
    ).toEqual(["etcd@0,0", "kube-apiserver@1,0", "kube-controller-manager@2,0", "kube-scheduler@2,1"]);
  });

  it("uses the deepest of several dependencies", () => {
    expect(cells([c("a"), c("b", "a"), c("c", "a", "b")])).toEqual(["a@0,0", "b@1,0", "c@2,0"]);
  });

  it("orders rows in a column by definition, even when a dependency is defined later", () => {
    expect(cells([c("x", "z"), c("y"), c("z")])).toEqual(["x@1,0", "y@0,0", "z@0,1"]);
  });

  it("ignores dependencies on unknown components", () => {
    expect(cells([c("a", "missing"), c("b", "a")])).toEqual(["a@0,0", "b@1,0"]);
  });

  it("breaks a cycle instead of looping, and gives the same answer every time", () => {
    const input = [c("a", "c"), c("b", "a"), c("c", "b")];
    expect(cells(input)).toEqual(["a@2,0", "b@0,0", "c@1,0"]);
    expect(cells(input)).toEqual(cells(input));
    expect(cells([c("self", "self")])).toEqual(["self@0,0"]);
  });

  it("keeps only the first of duplicated names", () => {
    expect(cells([c("a"), c("b", "a"), c("a", "b")])).toEqual(["a@0,0", "b@1,0"]);
  });

  it("returns nothing for no components", () => {
    expect(layoutComponents([])).toEqual([]);
  });
});
