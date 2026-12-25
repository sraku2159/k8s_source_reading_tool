import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import { ComponentStateSchema, type ComponentState } from "../gen/ui/v1/ui_pb";
import { applyState, componentStateLabel, findState, stateLabel } from "./componentState";

const at = (component: string, state: string, second?: number): ComponentState =>
  create(ComponentStateSchema, {
    component,
    state,
    time: second === undefined ? undefined : timestampFromDate(new Date(Date.UTC(2026, 11, 13, 0, 0, second))),
  });

describe("stateLabel", () => {
  it("names every state of the requirement", () => {
    expect(["building", "initializing", "running", "shutting-down", "failed"].map(stateLabel)).toEqual([
      "ビルド中",
      "初期化中",
      "起動中",
      "シャットダウン中",
      "失敗",
    ]);
  });

  it("says that the last build still runs after a failed build", () => {
    expect(componentStateLabel({ state: "failed", process: "running" })).toBe("失敗（前のビルドで動作中）");
    expect(componentStateLabel({ state: "failed", process: "failed" })).toBe("失敗");
    expect(componentStateLabel({ state: "running", process: "running" })).toBe("起動中");
  });

  it("shows unknown states as they are", () => {
    expect(stateLabel("paused")).toBe("paused");
    expect(stateLabel("")).toBe("不明");
  });
});

describe("applyState", () => {
  it("replaces the state of the same component and keeps the others", () => {
    const list = [at("etcd", "building", 1), at("kube-apiserver", "stopped", 1)];
    const got = applyState(list, at("etcd", "running", 2));
    expect(got.map((s) => `${s.component}:${s.state}`)).toEqual(["etcd:running", "kube-apiserver:stopped"]);
    expect(list[0].state).toBe("building");
  });

  it("appends a component it has not seen", () => {
    expect(applyState([at("etcd", "running")], at("test-component", "building")).map((s) => s.component)).toEqual([
      "etcd",
      "test-component",
    ]);
  });

  it("ignores a state older than the one it has", () => {
    const got = applyState([at("etcd", "running", 5)], at("etcd", "building", 3));
    expect(findState(got, "etcd")?.state).toBe("running");
  });
});
