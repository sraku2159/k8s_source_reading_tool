import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { ComponentSchema, ComponentStateSchema } from "../../gen/ui/v1/ui_pb";
import { toEdges, toNodes } from "./flow";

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
