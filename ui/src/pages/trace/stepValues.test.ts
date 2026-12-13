import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { ValueSchema } from "../../gen/common/v1/common_pb";
import { StepValuesSchema } from "../../gen/trace/v1/trace_pb";
import {
  describeValueText,
  describeValueType,
  frameValuesAt,
  hasChildren,
  hasUnreadContent,
  stackIndex,
  stepValuesErrorState,
} from "./stepValues";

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

describe("describeValueText", () => {
  it("shows the text, or why the value could not be read", () => {
    expect(describeValueText({ text: '"web"', unreadable: "" })).toBe('"web"');
    expect(describeValueText({ text: "", unreadable: "optimized away" })).toBe("読めませんでした（optimized away）");
  });
});

describe("hasUnreadContent and hasChildren", () => {
  it("tells a value with only a reference to its content from an opened one", () => {
    const pointer = value({ name: "d", text: "0xc000", ref: "0xc000" });
    expect(hasUnreadContent(pointer)).toBe(true);
    expect(hasChildren(pointer)).toBe(false);

    const opened = value({ name: "d", ref: "0xc000", children: [{ name: "Name", text: '"web"' }] });
    expect(hasUnreadContent(opened)).toBe(false);
    expect(hasChildren(opened)).toBe(true);

    expect(hasUnreadContent(value({ name: "err", ref: "0xc001", unreadable: "bad memory" }))).toBe(false);
  });
});

describe("stepValuesErrorState", () => {
  it("treats not_found as a step without values and other errors as a failure", () => {
    expect(stepValuesErrorState(new ConnectError("no values", Code.NotFound))).toEqual({ state: "none" });
    expect(stepValuesErrorState(new ConnectError("disk", Code.Internal))).toEqual({
      state: "failed",
      message: "値の取得に失敗しました（Internal）: disk",
    });
  });
});
