import { describe, expect, it } from "vitest";
import {
  navCollapsedKey,
  parseNavCollapsed,
  readNavCollapsed,
  serializeNavCollapsed,
  writeNavCollapsed,
  type NavCollapseStorage,
} from "./navCollapse";

/** 値を覚えるだけのフェイクの保存先。 */
function memoryStorage(initial: Record<string, string> = {}): NavCollapseStorage & { values: Record<string, string> } {
  const values = { ...initial };
  return {
    values,
    getItem: (key) => values[key] ?? null,
    setItem: (key, value) => {
      values[key] = value;
    },
  };
}

/** 読むのも書くのもエラーになる保存先（ブラウザの設定で localStorage を使えないとき）。 */
const brokenStorage: NavCollapseStorage = {
  getItem: () => {
    throw new Error("denied");
  },
  setItem: () => {
    throw new Error("denied");
  },
};

describe("parseNavCollapsed", () => {
  it("reads only the stored true as collapsed", () => {
    expect(parseNavCollapsed("true")).toBe(true);
    expect(parseNavCollapsed("false")).toBe(false);
    expect(parseNavCollapsed(null)).toBe(false);
    expect(parseNavCollapsed("yes")).toBe(false);
  });

  it("round-trips with serializeNavCollapsed", () => {
    for (const collapsed of [true, false]) {
      expect(parseNavCollapsed(serializeNavCollapsed(collapsed))).toBe(collapsed);
    }
  });
});

describe("readNavCollapsed and writeNavCollapsed", () => {
  it("keeps the choice in the storage under the key", () => {
    const storage = memoryStorage();
    expect(readNavCollapsed(storage)).toBe(false);
    writeNavCollapsed(storage, true);
    expect(storage.values[navCollapsedKey]).toBe("true");
    expect(readNavCollapsed(storage)).toBe(true);
    writeNavCollapsed(storage, false);
    expect(readNavCollapsed(storage)).toBe(false);
  });

  it("falls back to the expanded menu when there is no storage or it cannot be used", () => {
    expect(readNavCollapsed(undefined)).toBe(false);
    expect(readNavCollapsed(brokenStorage)).toBe(false);
    expect(() => writeNavCollapsed(brokenStorage, true)).not.toThrow();
    expect(() => writeNavCollapsed(undefined, true)).not.toThrow();
  });
});
