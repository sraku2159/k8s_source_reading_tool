import { describe, expect, it } from "vitest";
import { formatBytes } from "./bytes";

describe("formatBytes", () => {
  it("shows bytes below 1 KiB as they are, and larger sizes in binary units with one decimal", () => {
    expect(formatBytes(0n)).toBe("0 バイト");
    expect(formatBytes(1023n)).toBe("1023 バイト");
    expect(formatBytes(1536n)).toBe("1.5 KiB");
    expect(formatBytes(3n * 1024n ** 3n)).toBe("3.0 GiB");
    expect(formatBytes(5n * 1024n ** 5n)).toBe("5120.0 TiB");
  });
});
