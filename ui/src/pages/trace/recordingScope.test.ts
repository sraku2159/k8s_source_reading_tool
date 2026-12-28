import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { Operation, SubmittedObjectSchema } from "../../gen/trace/v1/trace_pb";
import { describeRecordingScope } from "./recordingScope";

describe("describeRecordingScope", () => {
  const web = create(SubmittedObjectSchema, {
    gvk: { group: "apps", version: "v1", kind: "Deployment" },
    namespace: "default",
    name: "web",
    operation: Operation.CREATE,
  });
  // バックエンドは、送信したオブジェクトがなくても、空の gvk を持つ object を返す。
  const none = create(SubmittedObjectSchema, { gvk: {} });

  it("names the submitted object, and says the trace is narrowed to it", () => {
    expect(describeRecordingScope({ state: "recording", traceId: "t1", object: web, startup: [], exited: [] })).toBe(
      "この記録は、apps/v1 Deployment default/web の送信（作成）で始めたものです。記録が終わると、送信したデータに関係しない処理を隠します。隠した処理は、トレースのページで出せます。",
    );
  });

  it("says a recording without a submission is narrowed to the first created object", () => {
    expect(describeRecordingScope({ state: "recording", traceId: "t1", object: none, startup: [], exited: [] })).toBe(
      "この記録は、送信を待たずに始めたものです。記録が終わると、記録の中で最初に作られたオブジェクトに関係しない処理を隠します。kube-apiserver が自分で作ったもの（Service の IPAddress など）は数えません。作られたオブジェクトがなければ、すべての処理を出します。隠した処理は、トレースのページで出せます。",
    );
  });

  it("says the recording of a start is not narrowed", () => {
    expect(
      describeRecordingScope({ state: "recording", traceId: "t1", object: none, startup: ["etcd"], exited: [] }),
    ).toBe("この記録は、etcd の起動の記録です。関係する処理への絞り込みはせず、すべての処理を出します。");
  });

  it("describes what the start button does while nothing is recorded or the state is not known", () => {
    const text = describeRecordingScope({ state: "idle" });
    expect(text).toMatch(/^「記録を始める」で始めた記録が終わると、記録の中で最初に作られたオブジェクトに/);
    expect(describeRecordingScope({ state: "unknown" })).toBe(text);
  });
});
