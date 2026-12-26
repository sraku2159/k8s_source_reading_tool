import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { ComponentSourceSchema, type PreparedSourceSchema } from "../../gen/ui/v1/ui_pb";
import { describePins, pinPlaceholder, startedPins, writtenPins } from "./componentPins";

const row = (component: string, source: MessageInitShape<typeof PreparedSourceSchema>) =>
  create(ComponentSourceSchema, { component, source });
const at = (ref: string, workingTree = false) => ({ resolved: { spec: { ref, workingTree } } });

describe("startedPins", () => {
  it("keeps only the references pinned for one component", () => {
    expect(
      startedPins([
        row("etcd", { name: "etcd", rule: "followed", build: at("v3.6.8") }),
        row("kube-apiserver", { name: "kubernetes", rule: "pinned", build: at("v1.36.0") }),
        row("kube-scheduler", { name: "kubernetes", rule: "component-pinned", build: at("v1.35.0") }),
        row("kube-proxy", { name: "kubernetes", rule: "component-pinned", build: at("", true) }),
      ]),
    ).toEqual({ "kube-scheduler": "v1.35.0" });
  });
});

describe("startedPins with the current components", () => {
  const sources = [row("kube-proxy", { name: "kubernetes", rule: "component-pinned", build: at("v1.35.0") })];
  it("drops the components that are gone from the definitions", () => {
    expect(startedPins(sources, [{ name: "etcd" }])).toEqual({});
    expect(startedPins(sources, [{ name: "kube-proxy" }])).toEqual({ "kube-proxy": "v1.35.0" });
    expect(startedPins(sources, [])).toEqual({ "kube-proxy": "v1.35.0" });
  });
});

describe("writtenPins and describePins", () => {
  it("drop blank inputs and trim the rest", () => {
    const pins = { etcd: " ", "kube-scheduler": " v1.35.0 ", "kube-proxy": "v1.34.0" };
    expect(writtenPins(pins)).toEqual({ "kube-scheduler": "v1.35.0", "kube-proxy": "v1.34.0" });
    expect(describePins(pins)).toBe("kube-scheduler は v1.35.0、kube-proxy は v1.34.0");
    expect(describePins({ etcd: "" })).toBeUndefined();
  });
});

describe("pinPlaceholder", () => {
  it("adds the version that a dependent component followed in the last start", () => {
    const sources = [
      row("etcd", { name: "etcd", dependency: { from: "kubernetes", expected: { ref: "v3.6.8" } } }),
      row("kube-apiserver", { name: "kubernetes" }),
    ];
    expect(pinPlaceholder("etcd", sources)).toBe("空なら Kubernetes のバージョンに合わせる（最後の起動では v3.6.8）");
    expect(pinPlaceholder("kube-apiserver", sources)).toBe("空なら Kubernetes のバージョンに合わせる");
    expect(pinPlaceholder("etcd", [])).toBe("空なら Kubernetes のバージョンに合わせる");
  });
});
