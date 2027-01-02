import { describe, expect, it, vi } from "vitest";
import { createPreference, type PreferenceStorage } from "./preference";

const codec = { parse: (raw: string | null) => (raw === null ? 1 : Number(raw)), format: String };

function memoryStorage(): PreferenceStorage & { values: Map<string, string> } {
  const values = new Map<string, string>();
  return {
    values,
    getItem: (key) => values.get(key) ?? null,
    setItem: (key, value) => {
      values.set(key, value);
    },
  };
}

describe("createPreference", () => {
  it("starts from the default and keeps the chosen value for the next time", () => {
    const storage = memoryStorage();
    const preference = createPreference("k", codec, () => storage);
    expect(preference.get()).toBe(1);
    preference.set(3);
    expect(preference.get()).toBe(3);
    // 次に開いたとき（同じ保存先で作り直したとき）も同じ値になる。
    expect(createPreference("k", codec, () => storage).get()).toBe(3);
  });

  it("tells every listener about a change until it is removed", () => {
    const storage = memoryStorage();
    const preference = createPreference("k", codec, () => storage);
    const first = vi.fn();
    const second = vi.fn();
    const remove = preference.subscribe(first);
    preference.subscribe(second);
    preference.set(2);
    remove();
    preference.set(3);
    expect(first).toHaveBeenCalledTimes(1);
    expect(second).toHaveBeenCalledTimes(2);
  });

  it.each<[string, () => PreferenceStorage | undefined]>([
    ["is missing", () => undefined],
    [
      "throws",
      () => {
        throw new Error("denied");
      },
    ],
    [
      "can be read but not written",
      () => ({
        getItem: () => "9",
        setItem: () => {
          throw new Error("full");
        },
      }),
    ],
  ])("keeps the chosen value until the page closes when the storage %s", (_, storage) => {
    const preference = createPreference("k", codec, storage);
    preference.set(4);
    expect(preference.get()).toBe(4);
  });
});
