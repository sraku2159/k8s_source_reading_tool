import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { ComponentSchema, ComponentStateSchema } from "../../gen/ui/v1/ui_pb";
import type { PositionState } from "./currentPosition";
import { highlightEdges, highlightNodes, toEdges, toNodes } from "./flow";

const component = (c: MessageInitShape<typeof ComponentSchema>) => create(ComponentSchema, c);

describe("toNodes", () => {
  it("places components by dependency and attaches their states", () => {
    const nodes = toNodes(
      [component({ name: "etcd" }), component({ name: "kube-apiserver", dependsOn: ["etcd"] })],
      [create(ComponentStateSchema, { component: "etcd", state: "running" })],
    );
    expect(nodes.map((n) => [n.id, n.position.x > 0, n.data.state])).toEqual([
      ["etcd", false, "running"],
      ["kube-apiserver", true, undefined],
    ]);
  });
});

describe("toEdges", () => {
  it("draws each connection once, from the component to its target, and skips unknown targets", () => {
    const edges = toEdges([
      component({ name: "etcd" }),
      component({
        name: "kube-apiserver",
        connections: [
          { to: "etcd", label: "storage" },
          { to: "etcd", label: "again" },
          { to: "missing", label: "" },
        ],
      }),
      component({ name: "kube-scheduler", connections: [{ to: "kube-apiserver", label: "" }] }),
    ]);
    expect(edges.map((e) => [e.source, e.target, e.label])).toEqual([
      ["kube-apiserver", "etcd", "storage"],
      ["kube-scheduler", "kube-apiserver", undefined],
    ]);
  });
});

describe("highlightNodes", () => {
  it("marks the current and the previous component and leaves the others", () => {
    const nodes = toNodes(
      [component({ name: "etcd" }), component({ name: "kube-apiserver" }), component({ name: "kube-scheduler" })],
      [],
    );
    const position: PositionState = {
      traceId: "t1",
      current: { component: "etcd", function: "f" },
      previous: "kube-apiserver",
      retired: [],
    };
    const got = highlightNodes(nodes, position);
    expect(got.map((n) => [n.id, n.data.position])).toEqual([
      ["etcd", "current"],
      ["kube-apiserver", "previous"],
      ["kube-scheduler", undefined],
    ]);
    expect(got[2]).toBe(nodes[2]);
  });
});

describe("highlightEdges", () => {
  const edges = toEdges([
    component({ name: "etcd" }),
    component({ name: "kube-apiserver", connections: [{ to: "etcd", label: "storage" }] }),
    component({ name: "kube-scheduler", connections: [{ to: "kube-apiserver", label: "watch" }] }),
  ]);
  const passed = (position: PositionState) =>
    highlightEdges(edges, position)
      .filter((e) => e.animated)
      .map((e) => e.id);
  const moved = (previous: string | undefined, current: string): PositionState => ({
    traceId: "t1",
    current: { component: current, function: "" },
    previous,
    retired: [],
  });

  it("highlights the line drawn from the previous component to the current one", () => {
    expect(passed(moved("kube-apiserver", "etcd"))).toEqual(["kube-apiserver->etcd"]);
  });

  it("highlights the line drawn the other way, since processing flows both ways", () => {
    expect(passed(moved("kube-apiserver", "kube-scheduler"))).toEqual(["kube-scheduler->kube-apiserver"]);
  });

  it("highlights nothing without a previous component or a line between them", () => {
    expect(passed(moved(undefined, "etcd"))).toEqual([]);
    expect(passed(moved("kube-scheduler", "etcd"))).toEqual([]);
    expect(passed({ retired: [] })).toEqual([]);
  });

  it("marks the highlighted line so that it can be told apart", () => {
    const [line] = highlightEdges(edges, moved("etcd", "kube-apiserver")).filter((e) => e.animated);
    expect(line).toMatchObject({ className: "passed", data: { passed: true } });
  });
});
