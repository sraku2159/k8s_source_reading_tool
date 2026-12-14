import { describe, expect, it } from "vitest";
import { matchesQuery } from "./textQuery";

describe("matchesQuery", () => {
  it.each([
    { query: "", texts: ["anything"], want: true },
    { query: "  ", texts: [], want: true },
    { query: "addr", texts: ["--address"], want: true },
    { query: "ADDR", texts: ["--address"], want: true },
    { query: " listen ", texts: ["--address", "The IP address on which to listen."], want: true },
    { query: "port", texts: ["--address", "The IP address on which to listen."], want: false },
    { query: "x", texts: [], want: false },
  ])("query $query in $texts is $want", ({ query, texts, want }) => {
    expect(matchesQuery(query, texts)).toBe(want);
  });
});
