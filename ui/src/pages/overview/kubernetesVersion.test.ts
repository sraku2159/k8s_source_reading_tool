import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { ComponentSourceSchema, LaunchMode } from "../../gen/ui/v1/ui_pb";
import { lastStartedVersion, lineProbeNotice, startRequest } from "./kubernetesVersion";

const source = (name: string, ref: string, workingTree = false) =>
  create(ComponentSourceSchema, {
    component: `${name}-component`,
    source: { name, build: { resolved: { spec: { location: "https://example.com/repo", ref, workingTree } } } },
  });

describe("startRequest", () => {
  it("pins only the kubernetes tag, without a location", () => {
    expect(startRequest({ version: " v1.37.0 " })).toEqual({ pins: { kubernetes: { ref: "v1.37.0" } } });
  });

  it("pins nothing when the version is blank, so the default is used", () => {
    expect(startRequest({ version: "  " })).toEqual({});
  });

  it("pins only the components whose version was written", () => {
    expect(startRequest({ version: "v1.36.0", pins: { "kube-scheduler": " v1.35.0", etcd: "" } })).toEqual({
      pins: { kubernetes: { ref: "v1.36.0" } },
      componentPins: { "kube-scheduler": { ref: "v1.35.0" } },
      launchMode: LaunchMode.AS_DEFINED,
    });
    expect(startRequest({ version: "", pins: { etcd: " " } })).toEqual({});
  });

  it("asks to delete the data only when chosen", () => {
    expect(startRequest({ version: "", resetData: true })).toEqual({ resetData: true });
    expect(startRequest({ version: "", resetData: false })).toEqual({});
  });

  it("asks to record the start only when chosen", () => {
    expect(startRequest({ version: "", record: true })).toEqual({ record: true });
    expect(startRequest({ version: "v1.37.0", record: true })).toEqual({
      pins: { kubernetes: { ref: "v1.37.0" } },
      record: true,
    });
  });

  it("sends the chosen way to pass the flags only when the versions differ", () => {
    expect(startRequest({ version: "", pins: { etcd: "v3.5.0" }, launch: "fitted" }).launchMode).toBe(
      LaunchMode.FITTED,
    );
    expect(startRequest({ version: "", launch: "as-defined" })).toEqual({});
  });
});

describe("lastStartedVersion", () => {
  it("skips the components with their own version", () => {
    const own = source("kubernetes", "v1.35.0");
    if (own.source) {
      own.source.rule = "component-pinned";
    }
    expect(lastStartedVersion([own, source("kubernetes", "v1.36.0")])).toBe("v1.36.0");
    const etcd = create(ComponentSourceSchema, {
      component: "etcd",
      source: { name: "etcd", dependency: { from: "kubernetes", fromCommit: "abc123" } },
    });
    expect(lastStartedVersion([etcd, own])).toBe("abc123");
  });

  it("reads the kubernetes reference of the last start", () => {
    expect(lastStartedVersion([source("etcd", "v3.6.8"), source("kubernetes", "v1.36.0")])).toBe("v1.36.0");
  });

  it("is empty before the first start and for a working tree", () => {
    expect(lastStartedVersion([])).toBe("");
    expect(lastStartedVersion([source("kubernetes", "", true)])).toBe("");
  });
});

describe("lineProbeNotice", () => {
  it("says nothing for the default and for versions with line probes", () => {
    expect(lineProbeNotice("")).toBeUndefined();
    expect(lineProbeNotice("v1.36.0")).toBeUndefined();
    expect(lineProbeNotice(" v1.37.0")).toBeUndefined();
  });

  it("explains what is lost for other versions", () => {
    expect(lineProbeNotice("v1.35.0")).toMatch(
      /^v1\.36\.0 と v1\.37\.0 以外のバージョンでは、行を観測する定義が使えません。/,
    );
  });
});
