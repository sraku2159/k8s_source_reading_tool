import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { VersionSkewSchema } from "../../gen/ui/v1/ui_pb";
import { describeSkew, describeUnknownSkew, outsideReasons, skewNotice, skewsOf } from "./versionSkew";

const skew = (init: MessageInitShape<typeof VersionSkewSchema>) =>
  create(VersionSkewSchema, { reference: "kube-apiserver", ...init });
const versions = (component: string, reference: string) => ({
  componentVersion: { version: component },
  referenceVersion: { version: reference },
});

const tooNew = skew({ component: "kube-scheduler", state: "too-new", maxOlder: 1, ...versions("1.37", "1.36") });
const tooOld = skew({ component: "kube-proxy", state: "too-old", maxOlder: 3, ...versions("1.32", "1.36") });
const within = skew({
  component: "kube-controller-manager",
  state: "within",
  maxOlder: 1,
  ...versions("1.35", "1.36"),
});
const unknown = skew({
  component: "kube-proxy",
  state: "unknown",
  componentVersion: { unknownReason: "ソースを取り出していません", unknownDetail: "no such directory" },
  referenceVersion: { version: "1.36" },
});

describe("version skew", () => {
  it("explains the pair with the versions and the official range", () => {
    expect(describeSkew(tooNew)).toBe(
      "kube-scheduler 1.37 は、kube-apiserver 1.36 より新しく、マイナーバージョンが 1 離れています。公式の範囲では、kube-apiserver より新しくできません。",
    );
    expect(describeSkew(tooOld)).toBe(
      "kube-proxy 1.32 は、kube-apiserver 1.36 より古く、マイナーバージョンが 4 離れています。公式の範囲は、3 バージョン前までです。",
    );
    expect(describeSkew(skew({ component: "kube-proxy", state: "too-new", ...versions("2.0", "1.36") }))).toContain(
      "kube-apiserver 1.36 より新しいです。",
    );
    expect(describeUnknownSkew(unknown)).toEqual({
      text: "kube-proxy と kube-apiserver: kube-proxy は、ソースを取り出していません。",
      detail: "kube-proxy: no such directory",
    });
  });

  it("shows only the pairs outside the range and the ones it cannot compare", () => {
    expect(skewNotice([within])).toBeUndefined();
    expect(skewNotice([within, unknown, tooOld, tooNew])).toEqual({ outside: [tooOld, tooNew], unknown: [unknown] });
    expect(Object.keys(outsideReasons([within, unknown, tooNew]))).toEqual(["kube-scheduler"]);
  });

  it("finds the pairs of a component on either side", () => {
    expect(skewsOf([within, tooNew, tooOld], "kube-proxy")).toEqual([tooOld]);
    expect(skewsOf([within, tooNew, tooOld], "kube-apiserver")).toHaveLength(3);
    expect(skewsOf([within, tooNew, tooOld], "etcd")).toEqual([]);
  });
});
