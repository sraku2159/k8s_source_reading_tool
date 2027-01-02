import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { ObservedPoint } from "../../gen/common/v1/common_pb";
import { StepSchema, StepValuesSchema } from "../../gen/trace/v1/trace_pb";
import { lineMeaning } from "./recordedPoint";
import type { StepValuesState } from "./stepValues";

const step = create(StepSchema, {
  stack: [
    { function: "go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut" },
    { function: "k8s.io/apiserver/pkg/storage/etcd3.(*store).Create" },
  ],
  extracted: { key: "/registry/pods/default/p", revision: "12", requester: "admin", parentGoroutine: "7", node: "" },
});
const loaded = (point?: ObservedPoint): StepValuesState => ({
  state: "loaded",
  values: create(StepValuesSchema, { frames: [{ point }, {}] }),
});

describe("lineMeaning", () => {
  it.each([
    [ObservedPoint.ENTRY, "関数に入ったところを記録しました。"],
    [ObservedPoint.LINE, "関数の途中の行に来たところを記録しました。"],
    [ObservedPoint.RETURN, "関数から戻るところを記録しました。"],
  ])("explains the recorded point %i with the values read there", (point, title) => {
    const meaning = lineMeaning(step, 0, loaded(point));
    expect(meaning?.title).toBe(title);
    // ほかの所から読んだ値と、読めなかった値は入れない。
    expect(meaning?.detail).toMatch(/読んだ値: キー（etcd か workqueue）、etcd の revision。$/);
  });

  it("says that the point is unknown when the trace does not hold it", () => {
    const unknown = "背景に色の付いた行は、記録したときに処理が来ていた行です。";
    expect(lineMeaning(step, 0, loaded())?.title).toBe(unknown);
    expect(lineMeaning(step, 0, loaded(99 as ObservedPoint))?.title).toBe(unknown);
    expect(lineMeaning(step, 0, { state: "none" })?.title).toBe(unknown);
  });

  it("explains a caller by the function it calls, without the values", () => {
    const meaning = lineMeaning(step, 1, { state: "loading" });
    expect(meaning?.title).toBe("背景に色の付いた行で、kubernetes.Client.OptimisticPut を呼んでいます。");
    expect(meaning?.detail).not.toContain("読んだ値");
  });

  it("says nothing until the values are read", () => {
    expect(lineMeaning(step, 0, { state: "loading" })).toBeUndefined();
    expect(lineMeaning(step, 0, { state: "recording" })).toBeUndefined();
  });
});
