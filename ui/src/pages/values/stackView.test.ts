import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { FrameValuesSchema, ValueSchema } from "../../gen/common/v1/common_pb";
import {
  emptyStackView,
  initialFrame,
  loadedValue,
  rememberedStacks,
  rememberView,
  rowPath,
  toggleDescribed,
  toggleOpened,
  withFrame,
  withLoaded,
  type StackView,
} from "./stackView";

describe("stackView", () => {
  it("opens and closes rows without touching the rest or the view it was given", () => {
    const path = rowPath("0/args", 2);
    const opened = toggleOpened(emptyStackView, path);
    const described = toggleDescribed(opened, "0/args/1");
    expect([[...described.opened], [...described.described]]).toEqual([["0/args/2"], ["0/args/1"]]);
    expect(toggleOpened(described, path).opened.size).toBe(0);
    expect(emptyStackView.opened.size).toBe(0);
  });

  it("keeps the opened rows and the content read later when another frame is chosen", () => {
    const content = create(ValueSchema, { type: "string", text: '"web"' });
    const view = withFrame(withLoaded(emptyStackView, "0/args/0", "r1", content), 3);
    expect(view.frame).toBe(3);
    expect([...view.opened]).toEqual(["0/args/0"]);
    expect(loadedValue(view, create(ValueSchema, { ref: "r1" }))).toBe(content);
    const other = create(ValueSchema, { ref: "r2" });
    expect(loadedValue(view, other)).toBe(other);
  });

  it("starts from the first frame that has variables", () => {
    const none = create(FrameValuesSchema);
    const some = create(FrameValuesSchema, { args: [{ name: "key" }] });
    expect(initialFrame([none, some, some])).toBe(1);
    expect(initialFrame([none, none])).toBe(0);
    expect(initialFrame([])).toBe(0);
  });

  it("forgets the stack that was changed the longest ago when there are too many", () => {
    let views: ReadonlyMap<string, StackView> = new Map();
    for (let i = 0; i < rememberedStacks; i++) {
      views = rememberView(views, `s${i}`, emptyStackView);
    }
    views = rememberView(views, "s0", withFrame(emptyStackView, 1));
    views = rememberView(views, "new", emptyStackView);
    expect(views.size).toBe(rememberedStacks);
    expect(views.has("s1")).toBe(false);
    expect(views.get("s0")?.frame).toBe(1);
  });
});
