import { describe, expect, it } from "vitest";
import { defaultRoute, startHash } from "./startHash";

describe("startHash", () => {
  it("ハッシュがあれば、そのまま使う", () => {
    expect(startHash("?route=%2Fbreakpoints", "#/snapshots?frame=1")).toBe("#/snapshots?frame=1");
  });

  it("ハッシュがなければ、?route= のページにする", () => {
    expect(startHash("?route=%2Ftraces%2Ft-read%2Fsteps%2Fs2", "")).toBe("#/traces/t-read/steps/s2");
  });

  it("どちらもなければ、データの送信のページにする", () => {
    expect(startHash("", "")).toBe(`#${defaultRoute}`);
  });
});
