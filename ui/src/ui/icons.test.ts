import { describe, expect, it } from "vitest";
import { breakpointStateIcon } from "./icons";

describe("breakpointStateIcon", () => {
  it("gives an icon to each state the backend returns, and none to an empty or unknown state", () => {
    expect(breakpointStateIcon("pending")).toBeDefined();
    expect(breakpointStateIcon("set")).toBeDefined();
    expect(breakpointStateIcon("failed")).toBeDefined();
    expect(breakpointStateIcon("")).toBeUndefined();
    expect(breakpointStateIcon("toString")).toBeUndefined();
  });
});
