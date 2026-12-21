import { describe, expect, it, vi } from "vitest";
import { closeWhenDone } from "./closeWhenDone";

describe("closeWhenDone", () => {
  it("closes when the operation succeeded and passes the result through", async () => {
    const close = vi.fn();
    await expect(closeWhenDone(Promise.resolve(true), close)).resolves.toBe(true);
    expect(close).toHaveBeenCalledOnce();
  });

  it("keeps it open when the operation failed", async () => {
    const close = vi.fn();
    await expect(closeWhenDone(Promise.resolve(false), close)).resolves.toBe(false);
    expect(close).not.toHaveBeenCalled();
  });
});
