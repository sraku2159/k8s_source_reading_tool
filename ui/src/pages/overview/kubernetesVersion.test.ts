import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
// バックエンドの判定（internal/core/domain の TestSourceSpecFixed）と同じ表。
import fixedRefs from "../../../../internal/core/domain/testdata/fixedrefs.json";
import { ComponentSourceSchema, LaunchMode } from "../../gen/ui/v1/ui_pb";
import {
  describeEmptyVersion,
  describePlannedVersion,
  isFixedRef,
  lastStartedVersion,
  startRequest,
  versionChange,
} from "./kubernetesVersion";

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

  it("asks to reset the settings only of the chosen components", () => {
    expect(startRequest({ version: "", resetSettings: ["kube-proxy"] })).toEqual({ resetSettings: ["kube-proxy"] });
    expect(startRequest({ version: "", resetSettings: [] })).toEqual({});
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

describe("describeEmptyVersion", () => {
  it.each([
    [{ needsVersion: true, started: "" }, "空のままでは起動できません"],
    [
      { needsVersion: false, started: "v1.36.0" },
      "開いたときは、最後に起動したバージョンが入っています。空にすると、デフォルト",
    ],
    [{ needsVersion: false, started: "" }, /^空なら、デフォルトのバージョンで起動します。$/],
  ])("tells what an empty input means for %o", (state, text) => {
    expect(describeEmptyVersion(state)).toMatch(text);
  });
});

describe("describePlannedVersion", () => {
  const known = { defaultVersion: "v1.36.0", started: "v1.20.15" };
  it.each([
    [{ version: " " }, known, "入力が空なので、デフォルトの v1.36.0 で起動します。"],
    [{ version: "" }, { ...known, defaultVersion: "" }, "入力が空なので、デフォルトのバージョンで起動します。"],
    [{ version: "v1.35.0" }, known, "v1.35.0 で起動します。"],
    [
      { version: "", pins: { "kube-apiserver": "v1.20.15" } },
      known,
      "入力が空なので、下でバージョンを個別に指定したコンポーネントを除き、デフォルトの v1.36.0 で起動します。",
    ],
  ])("describes %j", (input, versions, text) => {
    expect(describePlannedVersion(input, versions)).toBe(text);
  });
});

describe("isFixedRef", () => {
  it.each(fixedRefs)("agrees with the backend about $ref", ({ ref, fixed }) => {
    expect(isFixedRef(ref)).toBe(fixed);
  });
});

describe("versionChange", () => {
  const sources = [source("kubernetes", "v1.37.4")];
  const last = { sources, version: "v1.37.4", pins: { etcd: "v3.5.0" } };

  it("compares the version of the cluster and of each component with the last start", () => {
    expect(versionChange({ version: " v1.37.4 ", pins: { etcd: "v3.5.0", "kube-proxy": " " } }, last)).toBe("none");
    expect(versionChange({ version: "v1.38.0", pins: { etcd: "v3.5.0" } }, last)).toBe("changed");
    expect(versionChange({ version: "v1.37.4" }, last)).toBe("changed");
  });

  it("is none before the first start", () => {
    expect(versionChange({ version: "v1.38.0" }, { sources: [], version: "", pins: {} })).toBe("none");
  });

  it("is unknown when the last start is not known, was a working tree, or used a ref that can move", () => {
    expect(versionChange({ version: "v1.38.0" }, undefined)).toBe("unknown");
    expect(versionChange({ version: "v1.38.0" }, { sources, version: "", pins: {} })).toBe("unknown");
    expect(versionChange({ version: "master" }, { sources, version: "master", pins: {} })).toBe("unknown");
    const commit = "0123456789abcdef0123456789abcdef01234567";
    expect(versionChange({ version: commit }, { sources, version: commit, pins: {} })).toBe("none");
  });
});
