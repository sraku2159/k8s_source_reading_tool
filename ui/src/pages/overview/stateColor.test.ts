import { describe, expect, it } from "vitest";
import { stateColor } from "./stateColor";

describe("stateColor", () => {
  it("gives each known state its own color role and neutral to the rest", () => {
    expect(["building", "initializing", "running", "shutting-down", "failed"].map(stateColor)).toEqual([
      "progress",
      "info",
      "success",
      "stopping",
      "danger",
    ]);
    expect([undefined, "", "stopped", "unknown-state"].map(stateColor)).toEqual([
      "neutral",
      "neutral",
      "neutral",
      "neutral",
    ]);
  });
});
