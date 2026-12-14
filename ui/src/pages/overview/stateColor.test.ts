import { describe, expect, it } from "vitest";
import { stateColor } from "./stateColor";

describe("stateColor", () => {
  it("gives each known state its own color and gray to the rest", () => {
    expect(["building", "initializing", "running", "shutting-down", "failed"].map(stateColor)).toEqual([
      "yellow",
      "blue",
      "green",
      "grape",
      "red",
    ]);
    expect([undefined, "", "stopped", "unknown-state"].map(stateColor)).toEqual(["gray", "gray", "gray", "gray"]);
  });
});
