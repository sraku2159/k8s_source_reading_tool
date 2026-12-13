import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { BreakpointSchema, BreakpointStoppedSchema } from "../../gen/ui/v1/ui_pb";
import {
  describeBreakpointError,
  describeLocation,
  describeStopLocation,
  overlapNotice,
  parseLocation,
  reduceStops,
  sortedStops,
  stopKey,
  type Stops,
} from "./breakpoints";

const stop = (component: string, goroutine: bigint, breakpointId = "b1") =>
  create(BreakpointStoppedSchema, { component, goroutine, breakpointId, time: { seconds: 10n, nanos: 5 } });

describe("parseLocation", () => {
  it("reads a file and line", () => {
    const r = parseLocation(" pkg/controller/deployment/deployment_controller.go:590 ");
    expect(r.ok && r.location.file).toBe("pkg/controller/deployment/deployment_controller.go");
    expect(r.ok && r.location.line).toBe(590n);
    expect(r.ok && r.location.function).toBe("");
  });

  it("reads a function name", () => {
    const r = parseLocation("k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment");
    expect(r.ok && r.location.function).toBe(
      "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
    );
    expect(r.ok && r.location.file).toBe("");
  });

  it.each([
    ["", "関数の名前か「ファイル:行」を入れてください"],
    ["main.go:0", "行は1以上にしてください"],
    ["main.go 12", "関数の名前に空白は入りません。ファイルなら「ファイル:行」の形にしてください"],
  ])("rejects %j", (text, message) => {
    expect(parseLocation(text)).toEqual({ ok: false, message });
  });
});

describe("describing locations", () => {
  const bp = create(BreakpointSchema, { id: "b1", component: "etcd", location: { file: "a.go", line: 3n } });

  it("prefers file and line, and falls back to the function", () => {
    expect(describeLocation(bp.location)).toBe("a.go:3");
    expect(describeLocation(create(BreakpointSchema, { location: { function: "main.main" } }).location)).toBe(
      "main.main",
    );
    expect(describeLocation(undefined)).toBe("");
  });

  it("names a stop by its breakpoint, or says it was cleared", () => {
    expect(describeStopLocation(stop("etcd", 1n), [bp])).toBe("a.go:3");
    expect(describeStopLocation(stop("etcd", 1n, ""), [bp])).toBe("（外したブレークポイント）");
    expect(describeStopLocation(stop("etcd", 1n, "b9"), [bp])).toBe("b9");
  });
});

describe("overlapNotice", () => {
  it("says the line does not stop and names the probes, only when they overlap", () => {
    expect(overlapNotice(create(BreakpointSchema, { id: "b1", overlaps: ["kcm-line", "kcm-other"] }))).toBe(
      "この行には観測する箇所があるので止まりません。1行ずらしてください（観測する箇所: kcm-line, kcm-other）",
    );
    expect(overlapNotice(create(BreakpointSchema, { id: "b1" }))).toBeUndefined();
  });
});

describe("reduceStops", () => {
  it("replaces on load, adds on stop and removes on continue", () => {
    let s: Stops = new Map();
    s = reduceStops(s, { type: "loaded", stops: [stop("kube-scheduler", 1n), stop("etcd", 2n)] });
    expect(sortedStops(s).map((x) => x.component)).toEqual(["etcd", "kube-scheduler"]);
    const before = s;
    s = reduceStops(s, { type: "stopped", stop: stop("etcd", 9n) });
    expect(s.get("etcd")?.goroutine).toBe(9n);
    expect(before.get("etcd")?.goroutine).toBe(2n);
    s = reduceStops(s, { type: "continued", component: "etcd" });
    expect([...s.keys()]).toEqual(["kube-scheduler"]);
    s = reduceStops(s, { type: "loaded", stops: [] });
    expect(s.size).toBe(0);
  });

  it("gives a new key when the same component stops again", () => {
    expect(stopKey(stop("etcd", 1n))).not.toBe(stopKey(stop("etcd", 2n)));
    expect(stopKey(stop("etcd", 1n))).toBe(stopKey(stop("etcd", 1n)));
  });
});

describe("describeBreakpointError", () => {
  it("explains the code", () => {
    const err = new ConnectError(`component "etcd" is not running`, Code.FailedPrecondition);
    expect(describeBreakpointError("ブレークポイントを置くこと", err)).toBe(
      'ブレークポイントを置くことに失敗しました。コンポーネントが動いていないか、止まっていないか、ブレークポイントを使えない起動のしかたです（コンポーネントごとのコンテナを使っていないなど）（failed_precondition）: component "etcd" is not running',
    );
    expect(describeBreakpointError("x", new ConnectError("boom", Code.Internal))).toBe(
      "xに失敗しました（internal）: boom",
    );
  });
});
