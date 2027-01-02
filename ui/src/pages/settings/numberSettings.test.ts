import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { NumberSettingId, NumberSettingSchema } from "../../gen/ui/v1/settings_pb";
import { describeNumber, numberSettingGroups, parseNumber } from "./numberSettings";

describe("numberSettingGroups", () => {
  it("describes every setting of the backend once", () => {
    const shown = numberSettingGroups.flatMap((g) => g.settings.map((s) => s.id));
    const known = Object.values(NumberSettingId).filter(
      (id) => typeof id === "number" && id !== NumberSettingId.UNSPECIFIED,
    );
    expect(shown.toSorted()).toEqual(known.toSorted());
  });
});

describe("describeNumber", () => {
  it("tells where the value comes from", () => {
    expect(describeNumber(create(NumberSettingSchema, { value: 10 }), "秒")).toBe("10 秒（デフォルト）");
    expect(describeNumber(create(NumberSettingSchema, { value: 30, saved: true }), "秒")).toBe(
      "30 秒（この画面で保存した値）",
    );
  });
});

describe("parseNumber", () => {
  const range = { min: 0, max: 10 };

  it.each(["0", "10", " 3 "])("reads %j", (text) => {
    expect(parseNumber(text, range)).toEqual({ ok: true, value: Number(text) });
  });

  it.each(["", "-1", "11", "1.5", "３", "1e1"])("refuses %j", (text) => {
    expect(parseNumber(text, range)).toEqual({ ok: false, message: "0 から 10 までの整数で入れてください" });
  });
});
