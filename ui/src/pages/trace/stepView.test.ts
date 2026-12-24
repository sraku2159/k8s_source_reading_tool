import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { CorrelationKeySchema } from "../../gen/trace/v1/trace_pb";
import { TraceSchema } from "../../gen/ui/v1/ui_pb";
import { buildStepView, describeBasis } from "./stepView";

const key = (kind: string, value: string) => create(CorrelationKeySchema, { kind, value });
const trace = (init: MessageInitShape<typeof TraceSchema>) => create(TraceSchema, init);

describe("describeBasis", () => {
  it.each([
    ["resourceVersion", "1234", [{ label: "resourceVersion", value: "1234" }]],
    ["workqueue-key", "default/web", [{ label: "workqueue のキー", value: "default/web" }]],
    ["goroutine", "7", [{ label: "goroutine", value: "7" }]],
    ["audit-id", "a1b2", [{ label: "Audit-ID", value: "a1b2" }]],
    ["uid", "u-1", [{ label: "UID", value: "u-1" }]],
    ["pod-name", "default/web-1", [{ label: "Pod の名前", value: "default/web-1" }]],
    [
      "etcd-key-revision",
      "/registry/deployments/default/web@12",
      [
        { label: "etcd のキー", value: "/registry/deployments/default/web" },
        { label: "revision", value: "12" },
      ],
    ],
    // キーに @ があっても、最後の @ で分ける。
    [
      "etcd-key-revision",
      "/registry/a@b@3",
      [
        { label: "etcd のキー", value: "/registry/a@b" },
        { label: "revision", value: "3" },
      ],
    ],
    ["etcd-key-revision", "/registry/a", [{ label: "etcd のキーと revision", value: "/registry/a" }]],
    ["new-rule-kind", "x", [{ label: "new-rule-kind", value: "x" }]],
  ])("%s=%s", (kind, value, want) => {
    expect(describeBasis(key(kind, value))).toEqual(want);
  });
});

const steps = [
  { id: "s1", component: "kube-apiserver" },
  { id: "s2", component: "etcd" },
  { id: "s3", component: "kube-controller-manager" },
  { id: "s4", component: "kube-scheduler" },
];

describe("buildStepView", () => {
  it("lists the links from earlier steps then to later steps, each in the order of the other step", () => {
    const t = trace({
      steps,
      result: {
        links: [
          { from: "s2", to: "s4", rule: "r3", basis: [{ kind: "resourceVersion", value: "9" }] },
          { from: "s2", to: "s3", rule: "r2", basis: [{ kind: "resourceVersion", value: "9" }] },
          { from: "s1", to: "s2", rule: "r1", basis: [{ kind: "etcd-key-revision", value: "/registry/x@9" }] },
          { from: "s3", to: "s4", rule: "other", basis: [{ kind: "goroutine", value: "1" }] },
        ],
      },
    });
    const view = buildStepView(t, "s2");
    expect(view?.order).toBe(2);
    expect(view?.recording).toBe(false);
    expect(view?.uncorrelated).toBe(false);
    expect(view?.links.map((l) => [l.direction, l.other.id, l.other.order, l.rule])).toEqual([
      ["from", "s1", 1, "r1"],
      ["to", "s3", 3, "r2"],
      ["to", "s4", 4, "r3"],
    ]);
    expect(view?.links[0]?.basis.map((b) => b.value)).toEqual(["/registry/x@9"]);
    expect(view?.links[0]?.other.step?.component).toBe("kube-apiserver");
  });

  it("keeps a link to a step the trace does not have, with only its ID, after the known ones", () => {
    const t = trace({
      steps,
      result: {
        links: [
          { from: "s1", to: "gone", rule: "r", basis: [{ kind: "uid", value: "u" }] },
          { from: "s1", to: "s3", rule: "r", basis: [{ kind: "uid", value: "u" }] },
        ],
      },
    });
    const links = buildStepView(t, "s1")?.links ?? [];
    expect(links.map((l) => [l.other.id, l.other.order, l.other.step])).toEqual([
      ["s3", 3, t.steps[2]],
      ["gone", undefined, undefined],
    ]);
  });

  it("gives the access when the other end of a link is a Service access, after the steps", () => {
    const t = trace({
      steps,
      accesses: [{ id: "a1", component: "kube-proxy" }],
      result: {
        links: [
          { from: "s1", to: "a1", rule: "pod-endpoint", basis: [{ kind: "pod-ip", value: "10.244.0.9" }] },
          { from: "s1", to: "s3", rule: "r", basis: [{ kind: "uid", value: "u" }] },
        ],
      },
    });
    const links = buildStepView(t, "s1")?.links ?? [];
    expect(links.map((l) => [l.other.id, l.other.order, l.other.step, l.other.access?.component])).toEqual([
      ["s3", 3, t.steps[2], undefined],
      ["a1", undefined, undefined, "kube-proxy"],
    ]);
  });

  it("marks recording traces and uncorrelated steps", () => {
    expect(buildStepView(trace({ steps }), "s1")).toMatchObject({ recording: true, uncorrelated: false, links: [] });
    expect(buildStepView(trace({ steps, result: { uncorrelated: ["s4"] } }), "s4")).toMatchObject({
      recording: false,
      uncorrelated: true,
      order: 4,
    });
  });

  it("returns undefined for a step the trace does not have", () => {
    expect(buildStepView(trace({ steps }), "nope")).toBeUndefined();
  });
});
