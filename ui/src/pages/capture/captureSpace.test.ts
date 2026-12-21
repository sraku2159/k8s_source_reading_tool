import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { CaptureSizeSource, CaptureSpaceComponentSchema, CaptureSpaceFunctionSchema } from "../../gen/ui/v1/ui_pb";
import {
  componentExpected,
  describeFunctionEstimate,
  describeSizeSource,
  expectedTerms,
  upperTerms,
} from "./captureSpace";

const mib = 1024n ** 2n;
const fn = (init: Parameters<typeof create<typeof CaptureSpaceFunctionSchema>>[1]) =>
  create(CaptureSpaceFunctionSchema, {
    component: "kube-controller-manager",
    function: "f",
    limit: 3,
    processes: 2,
    ...init,
  });

describe("captureSpace", () => {
  it("fills the values into the formula for a function", () => {
    const f = fn({
      sizeMax: 10n * mib,
      sizeMean: 8n * mib,
      sizeSamples: 4,
      sizeSource: CaptureSizeSource.COMPONENT,
      upper: 60n * mib,
      hasExpected: true,
      samples: 2,
      sameGoal: true,
      expectedHits: 2.5,
      expected: 20n * mib,
    });
    expect(describeSizeSource(f)).toBe("kube-controller-manager の新しい 4 個から");
    expect(upperTerms(f)).toBe("10.0 MiB × 3 回 × 2 プロセス = 60.0 MiB");
    expect(expectedTerms(f)).toBe("8.0 MiB × 2.5 回（このゴールの記録 2 件の平均）= 20.0 MiB");
    expect(describeFunctionEstimate(f)).toBe(
      "大きさは kube-controller-manager の新しい 4 個から出します。U は 10.0 MiB × 3 回 × 2 プロセス = 60.0 MiB。" +
        "E は 8.0 MiB × 2.5 回（このゴールの記録 2 件の平均）= 20.0 MiB。",
    );
  });

  it("says where the size came from when the component has no snapshot, and when nothing is left", () => {
    expect(describeSizeSource(fn({ sizeSource: CaptureSizeSource.OTHER_COMPONENTS, sizeSamples: 3 }))).toBe(
      "kube-controller-manager のものがないので、ほかのコンポーネントの新しい 3 個から",
    );
    const unknown = fn({});
    expect(describeSizeSource(unknown)).toBe("残っているスナップショットがないので見積もれません");
    expect(upperTerms(unknown)).toBe("");
    expect(expectedTerms(unknown)).toBe("見積もれません");
    expect(describeFunctionEstimate(unknown)).toBe(
      "残っているスナップショットがないので大きさを見積もれず、U にも E にも入れません。",
    );
    expect(
      describeFunctionEstimate(fn({ sizeSource: CaptureSizeSource.COMPONENT, sizeSamples: 1, upper: mib })),
    ).toMatch(
      /^大きさは kube-controller-manager の新しい 1 個から出します。U は .*。E はこれまでの記録がないので出せません。$/,
    );
  });

  it("shows the component's E as the sum of the functions that have one, and counts the others", () => {
    const c = create(CaptureSpaceComponentSchema, {
      component: "kube-controller-manager",
      hasExpected: true,
      expected: 20n * mib,
    });
    const withE = fn({ function: "a", hasExpected: true, expected: 20n * mib });
    const noHistory = fn({ function: "b", sizeSource: CaptureSizeSource.COMPONENT });
    const otherComponent = fn({ component: "kube-scheduler", function: "c" });
    expect(componentExpected(c, [withE, noHistory, otherComponent])).toEqual({ expected: 20n * mib, excluded: 1 });
    expect(componentExpected(c, [withE])).toEqual({ expected: 20n * mib, excluded: 0 });
    expect(componentExpected(create(CaptureSpaceComponentSchema, { hasExpected: false }), [noHistory])).toBeUndefined();
  });
});
