import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { ComponentSchema, ComponentStateSchema } from "../../gen/ui/v1/ui_pb";
import { initialPositionState, type PositionState } from "./currentPosition";
import { summarize, summaryParam, summarySearch } from "./summary";

const components = (
  [
    { name: "etcd" },
    { name: "kube-apiserver", dependsOn: ["etcd"], connections: [{ to: "etcd", label: "storage" }] },
    {
      name: "kube-scheduler",
      dependsOn: ["kube-apiserver", "gone"],
      connections: [{ to: "kube-apiserver", label: "watch" }, { to: "kube-apiserver", label: "bind" }, { to: "gone" }],
    },
    { name: "kube-controller-manager", connections: [{ to: "kube-apiserver", label: "watch" }] },
  ] satisfies MessageInitShape<typeof ComponentSchema>[]
).map((c) => create(ComponentSchema, c));

const running = create(ComponentStateSchema, { component: "kube-apiserver", state: "running" });

describe("summarize", () => {
  it("is undefined for a component that the diagram does not draw", () => {
    expect(summarize("kubelet", components, [], initialPositionState)).toBeUndefined();
  });

  it("collects the state and both ends of the connections", () => {
    expect(summarize("kube-apiserver", components, [running], initialPositionState)).toEqual({
      name: "kube-apiserver",
      state: running,
      dependsOn: ["etcd"],
      outgoing: [{ name: "etcd", label: "storage" }],
      incoming: [
        { name: "kube-scheduler", label: "watch" },
        { name: "kube-controller-manager", label: "watch" },
      ],
      position: undefined,
      function: "",
    });
  });

  it("drops unknown components and the second connection to the same one", () => {
    const got = summarize("kube-scheduler", components, [], initialPositionState);
    expect(got?.state).toBeUndefined();
    expect(got?.dependsOn).toEqual(["kube-apiserver"]);
    expect(got?.outgoing).toEqual([{ name: "kube-apiserver", label: "watch" }]);
    expect(got?.incoming).toEqual([]);
  });

  it.each<[string, PositionState, string | undefined, string]>([
    [
      "current",
      { traceId: "t1", current: { component: "etcd", function: "kv.Put" }, previous: "kube-apiserver", retired: [] },
      "current",
      "kv.Put",
    ],
    [
      "previous",
      { traceId: "t1", current: { component: "kube-apiserver", function: "h.Create" }, previous: "etcd", retired: [] },
      "previous",
      "",
    ],
    ["not passing", initialPositionState, undefined, ""],
  ])("tells whether the processing passes it (%s)", (_, position, want, fn) => {
    const got = summarize("etcd", components, [], position);
    expect(got?.position).toBe(want);
    expect(got?.function).toBe(fn);
  });
});

describe("summarySearch", () => {
  it("puts the name in the query", () => {
    expect(summarySearch("kube-apiserver")).toBe(`?${summaryParam}=kube-apiserver`);
    expect(new URLSearchParams(summarySearch("a&b")).get(summaryParam)).toBe("a&b");
  });
});
