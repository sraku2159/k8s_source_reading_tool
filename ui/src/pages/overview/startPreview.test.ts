import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { ComponentPreviewSchema, DataPreviewSchema, DataSourcePreviewSchema } from "../../gen/ui/v1/ui_pb";
import {
  changedDataSources,
  dataRisk,
  describeBuild,
  describeDataSource,
  describeNotLocal,
  describeVersions,
  summarizeGo,
  summarizeStart,
} from "./startPreview";

const component = (init: MessageInitShape<typeof ComponentPreviewSchema>) => create(ComponentPreviewSchema, init);
const written = (init: MessageInitShape<typeof DataSourcePreviewSchema>) =>
  describeDataSource(
    create(DataSourcePreviewSchema, { source: "kubernetes", newestRef: "v1.36.0", newestCommit: "abc", ...init }),
  );

describe("describeVersions", () => {
  it.each([
    [{ planned: { ref: "v1.35.0" }, previous: { ref: "v1.36.0" } }, "v1.36.0 → v1.35.0"],
    [{ planned: { ref: "v1.36.0" }, previous: { ref: "v1.36.0" } }, "v1.36.0"],
    [{ planned: { ref: "v1.36.0" } }, "v1.36.0"],
    [{ previous: { ref: "v3.6.8" } }, "v3.6.8 → 起動してから決まる"],
    [{}, "起動してから決まる（Kubernetes のソースを取り出して読む）"],
    [{ planned: { location: "/src/k8s", workingTree: true } }, "作業ツリー（/src/k8s）"],
  ])("describes %o", (init, want) => {
    expect(describeVersions(component(init))).toBe(want);
  });
});

describe("describeBuild", () => {
  it("explains the reason, and shows unknown values as they are", () => {
    expect(describeBuild({ build: "build", reason: "edited" })).toContain("重ねていた書き換えを外し");
    expect(describeBuild({ build: "undecided", reason: "new" })).toBe("undecided new");
  });
});

describe("summarizeStart", () => {
  it("counts the builds and the processes to restart", () => {
    const got = summarizeStart([
      component({ build: "build", running: true }),
      component({ build: "reuse", running: true }),
      component({ build: "undecided" }),
    ]);
    expect(got.build).toBe(
      "1 個をビルドします。1 個は前のビルドを使います。1 個は、ビルドするかが起動してから決まります。",
    );
    expect(got.process).toContain("動いている 2 個のプロセスを止めて、3 個すべてを起動し直します");
    expect(summarizeStart([component({ build: "build" })]).process).toContain("いま動いているプロセスはありません");
  });

  it("does not talk about the result of the builds when nothing is built", () => {
    const reused = component({ build: "reuse", running: true });
    expect(summarizeStart([reused, reused])).toEqual({
      build: "2 個は前のビルドを使います。",
      process: "動いている 2 個のプロセスを止めて、2 個すべてを起動し直します。",
    });
    expect(summarizeStart([component({ build: "reuse" })]).process).toBe(
      "いま動いているプロセスはありません。1 個を起動します。",
    );
  });
});

describe("summarizeGo", () => {
  it("groups the components that are built with another Go, and lists the undecided ones", () => {
    const old = { version: "1.8.7", declared: "1.7.5", reason: "arm64 用の配布がありません。" };
    const same = { version: "1.26.2", declared: "1.26.2" };
    expect(
      summarizeGo([
        component({ component: "etcd", build: "undecided" }),
        component({ component: "kube-apiserver", build: "build", go: old }),
        component({ component: "kube-scheduler", build: "build", go: old }),
        component({ component: "kube-proxy", build: "build", go: same }),
        component({ component: "kube-controller-manager", build: "reuse", go: old }),
      ]),
    ).toEqual({
      replaced: [
        {
          text: "kube-apiserver、kube-scheduler は、ソースに書かれた Go 1.7.5 の代わりに、Go 1.8.7 でビルドします。",
          reason: "arm64 用の配布がありません。",
        },
      ],
      undecided: ["etcd"],
    });
  });
});

describe("describeNotLocal", () => {
  it("names each version that has to be fetched once", () => {
    const planned = { ref: "v1.38.1" };
    const got = describeNotLocal([
      component({ component: "etcd", planned: { ref: "v3.7.0" } }),
      component({ component: "kube-apiserver", planned, notLocal: true }),
      component({ component: "kube-scheduler", planned, notLocal: true }),
    ]);
    expect(got).toMatch(/^v1\.38\.1 のソースは手元にありません。/);
    expect(got).toContain("つながらないと、ここで起動に失敗します。");
    expect(describeNotLocal([component({ component: "etcd", planned })])).toBeUndefined();
  });
});

describe("describeDataSource", () => {
  it("warns only when an older version opens the data", () => {
    expect(written({ planned: { ref: "v1.35.0" }, order: "older" })).toMatchObject({ warn: true });
    expect(written({ planned: { ref: "v1.36.0" }, order: "not-older" })).toEqual({
      text: "kubernetes v1.36.0 が書いたデータを v1.36.0 で開きます。",
      warn: false,
    });
    expect(written({ planned: { ref: "master" }, order: "unknown" }).text).toContain("比べられません");
    expect(written({ order: "unknown", newestRef: "", newestCommit: "0123456789abcdef" }).text).toBe(
      "kubernetes コミット 0123456789ab が書いたデータを、起動してから決まるバージョンの kubernetes で開きます。",
    );
  });
});

it("names every source whose version changes, not only etcd", () => {
  const source = (name: string, newestRef: string, planned: string) => ({
    source: name,
    newestRef,
    planned: { ref: planned },
  });
  const data = [
    create(DataPreviewSchema, {
      component: "etcd",
      sources: [
        source("etcd", "v3.6.0", "v3.7.3"),
        source("kubernetes", "v1.36.0", "v1.38.0"),
        source("same", "v1.0.0", "v1.0.0"),
      ],
    }),
  ];
  expect(changedDataSources(data)).toEqual(["etcd", "kubernetes"]);
  expect(changedDataSources([create(DataPreviewSchema, { component: "etcd", incomplete: true })])).toEqual([]);
});

describe("dataRisk", () => {
  const written = { source: "etcd", newestRef: "v3.6.5", newestCommit: "abc" };
  it.each([
    [{ ...written, planned: { ref: "v3.5.0" }, order: "older" }, "older"],
    [{ ...written, planned: { ref: "v3.7.0" }, order: "not-older" }, "newer"],
    [{ ...written, planned: { ref: "v3.6.5" }, order: "not-older" }, undefined],
    // バージョンを下げるときも、etcd のバージョンは起動してから決まることがある。上げると決めつけない。
    [{ ...written, order: "unknown" }, "either"],
    [{ ...written, planned: { ref: "main" }, order: "unknown" }, "either"],
  ])("of %j is %s", (source, want) => {
    expect(dataRisk([create(DataPreviewSchema, { component: "etcd", sources: [source] })])).toBe(want);
  });

  it("is not known when nothing says which version wrote the data", () => {
    expect(dataRisk([create(DataPreviewSchema, { component: "etcd", incomplete: true })])).toBe("either");
    expect(dataRisk([])).toBeUndefined();
  });
});
