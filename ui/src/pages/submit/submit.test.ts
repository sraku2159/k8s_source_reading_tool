import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { create } from "@bufbuild/protobuf";
import { ObjectKindSchema, RecordingFailureReason, RecordingStartFailureSchema } from "../../gen/ui/v1/ui_pb";
import { codeName } from "../../api/failure";
import {
  describeFailure,
  describeRecordingFailure,
  kindKey,
  kindLabel,
  kindOfManifest,
  recordingFailures,
} from "./submit";

describe("kindKey and kindLabel", () => {
  it("shows only the version for the core group", () => {
    const pod = { group: "", version: "v1", kind: "Pod" };
    expect(kindKey(pod)).toBe("/v1/Pod");
    expect(kindLabel(pod)).toBe("v1 Pod");
  });

  it("shows the group and the version for other groups", () => {
    const deploy = { group: "apps", version: "v1", kind: "Deployment" };
    expect(kindKey(deploy)).toBe("apps/v1/Deployment");
    expect(kindLabel(deploy)).toBe("apps/v1 Deployment");
  });

  it("gives different keys to kinds that differ only in the group", () => {
    expect(kindKey({ group: "a.example.com", version: "v1", kind: "Widget" })).not.toBe(
      kindKey({ group: "b.example.com", version: "v1", kind: "Widget" }),
    );
  });
});

describe("codeName", () => {
  const cases: [Code, string][] = [
    [Code.NotFound, "not_found"],
    [Code.AlreadyExists, "already_exists"],
    [Code.InvalidArgument, "invalid_argument"],
    [Code.FailedPrecondition, "failed_precondition"],
    [Code.Internal, "internal"],
  ];
  for (const [code, want] of cases) {
    it(`names ${want}`, () => {
      expect(codeName(code)).toBe(want);
    });
  }
});

describe("describeFailure", () => {
  it("explains a known code and keeps the message from the backend", () => {
    const err = new ConnectError('pods "web" already exists', Code.AlreadyExists);
    expect(describeFailure("送信", err)).toBe(
      '送信に失敗しました。同じ名前のオブジェクトがすでにあります（already_exists）: pods "web" already exists',
    );
  });

  it("shows only the code name for a code without an explanation", () => {
    const err = new ConnectError("slow down", Code.ResourceExhausted);
    expect(describeFailure("送信", err)).toBe("送信に失敗しました（resource_exhausted）: slow down");
  });

  it("treats an error that is not a ConnectError as unknown", () => {
    expect(describeFailure("種類の一覧の取得", new Error("boom"))).toBe(
      "種類の一覧の取得に失敗しました（unknown）: boom",
    );
  });
});

describe("recordingFailures", () => {
  const failure = create(RecordingStartFailureSchema, {
    component: "kube-apiserver",
    reason: RecordingFailureReason.PERMISSION_DENIED,
    message: "operation not permitted",
  });

  it("returns the reasons attached to a failed precondition", () => {
    const err = new ConnectError("start recording", Code.FailedPrecondition, undefined, [
      { desc: RecordingStartFailureSchema, value: failure },
    ]);
    expect(recordingFailures(err).map((f) => [f.component, f.reason])).toEqual([
      ["kube-apiserver", RecordingFailureReason.PERMISSION_DENIED],
    ]);
  });

  it("returns nothing for other errors", () => {
    expect(recordingFailures(new ConnectError("cluster is not running", Code.FailedPrecondition))).toEqual([]);
    expect(
      recordingFailures(
        new ConnectError("x", Code.Internal, undefined, [{ desc: RecordingStartFailureSchema, value: failure }]),
      ),
    ).toEqual([]);
    expect(recordingFailures(new Error("network"))).toEqual([]);
  });
});

describe("describeRecordingFailure", () => {
  it("names the component and the reason", () => {
    const f = create(RecordingStartFailureSchema, {
      component: "etcd",
      reason: RecordingFailureReason.AGENT_UNREACHABLE,
    });
    expect(describeRecordingFailure(f)).toBe("etcd: コンポーネントのコンテナのエージェントにつながりません");
  });

  it("leaves out the component when it is unknown", () => {
    const f = create(RecordingStartFailureSchema, { reason: RecordingFailureReason.OTHER });
    expect(describeRecordingFailure(f)).toBe("そのほかの理由です");
  });
});

describe("kindOfManifest", () => {
  const kinds = [
    { group: "apps", version: "v1", kind: "Deployment" },
    { group: "", version: "v1", kind: "Pod" },
    { group: "example.com", version: "v1alpha1", kind: "Widget" },
  ].map((k) => create(ObjectKindSchema, k));

  it("finds the kind by apiVersion and kind, core ones without a group", () => {
    expect(kindOfManifest("apiVersion: apps/v1\nkind: Deployment\n", kinds)?.kind).toBe("Deployment");
    expect(kindOfManifest("apiVersion: v1\nkind: Pod\n", kinds)?.kind).toBe("Pod");
    expect(kindOfManifest("apiVersion: example.com/v1alpha1\nkind: Widget\n", kinds)?.kind).toBe("Widget");
  });

  it("finds nothing for an unknown kind, another version, or YAML it cannot read", () => {
    expect(kindOfManifest("apiVersion: v1\nkind: Secret\n", kinds)).toBeUndefined();
    expect(kindOfManifest("apiVersion: apps/v2\nkind: Deployment\n", kinds)).toBeUndefined();
    expect(kindOfManifest("kind: Deployment\n", kinds)).toBeUndefined();
    expect(kindOfManifest("a: [", kinds)).toBeUndefined();
    expect(kindOfManifest("- a\n", kinds)).toBeUndefined();
  });
});
