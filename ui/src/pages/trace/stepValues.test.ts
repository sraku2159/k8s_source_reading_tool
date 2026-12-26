import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { ObservedPoint, ValueSchema } from "../../gen/common/v1/common_pb";
import { StepValuesSchema } from "../../gen/trace/v1/trace_pb";
import { describeValueType, frameValuesAt, hasUnreadContent, stackIndex, stepValuesErrorState } from "./stepValues";

const value = (init: Parameters<typeof create<typeof ValueSchema>>[1]) => create(ValueSchema, init);

describe("stackIndex", () => {
  it("turns the depth of the flow (outermost caller first) into the index of the stack (observed function first)", () => {
    expect([0, 1, 2].map((depth) => stackIndex(depth, 3))).toEqual([2, 1, 0]);
  });
});

describe("frameValuesAt", () => {
  const values = create(StepValuesSchema, {
    frames: [{ args: [{ name: "d" }] }, {}, { locals: [{ name: "err" }] }],
  });

  it("returns the values of a frame that has arguments or locals", () => {
    expect(frameValuesAt(values, 0)?.args.map((v) => v.name)).toEqual(["d"]);
    expect(frameValuesAt(values, 2)?.locals.map((v) => v.name)).toEqual(["err"]);
  });

  it("returns undefined for a frame without values and for a frame past the recorded ones", () => {
    expect(frameValuesAt(values, 1)).toBeUndefined();
    expect(frameValuesAt(values, 3)).toBeUndefined();
  });

  it("returns a frame without values when it omits variables that have no value yet", () => {
    const entry = create(StepValuesSchema, {
      frames: [{ point: ObservedPoint.ENTRY }, { point: ObservedPoint.UNSPECIFIED }],
    });
    expect(frameValuesAt(entry, 0)).toBeDefined();
    expect(frameValuesAt(entry, 1)).toBeUndefined();
  });
});

describe("describeValueType", () => {
  it("puts the held type in parentheses after the interface type, as Delve does", () => {
    expect(describeValueType({ type: "interface {}", concreteType: "*apps.Deployment" })).toBe(
      "interface {}(*apps.Deployment)",
    );
    expect(describeValueType({ type: "io.Reader", concreteType: "*os.File" })).toBe("io.Reader(*os.File)");
  });

  it("shows only the interface type for a nil interface", () => {
    expect(describeValueType({ type: "error", concreteType: "" })).toBe("error");
  });

  it("shows one type when the concrete type is missing or the same", () => {
    expect(describeValueType({ type: "string", concreteType: "" })).toBe("string");
    expect(describeValueType({ type: "*apps.Deployment", concreteType: "*apps.Deployment" })).toBe("*apps.Deployment");
    expect(describeValueType({ type: "", concreteType: "*apps.Deployment" })).toBe("*apps.Deployment");
  });
});

describe("hasUnreadContent", () => {
  it("tells a value with only a reference to its content from an opened one", () => {
    const pointer = value({ name: "d", text: "0xc000", ref: "0xc000" });
    expect(hasUnreadContent(pointer)).toBe(true);

    const opened = value({ name: "d", ref: "0xc000", children: [{ name: "Name", text: '"web"' }] });
    expect(hasUnreadContent(opened)).toBe(false);

    expect(hasUnreadContent(value({ name: "err", ref: "0xc001", unreadable: "bad memory" }))).toBe(false);
  });
});

describe("stepValuesErrorState", () => {
  it("treats not_found as a step without values and other errors as a failure", () => {
    expect(stepValuesErrorState(new ConnectError("no values", Code.NotFound))).toEqual({ state: "none" });
    expect(stepValuesErrorState(new ConnectError("disk", Code.Internal))).toEqual({
      state: "failed",
      failure: {
        text: "変数の取得に失敗しました。原因は「元のエラーを見る」で確かめてください。",
        detail: "[internal] disk",
      },
    });
  });
});
