import { describe, expect, it } from "vitest";
import { filterDescribed, type DescribedItem } from "./describedItems";

const items: DescribedItem[] = [
  { value: "a", label: "hostname", description: "Specifies the hostname of the Pod." },
  { value: "b", label: "dnsPolicy", description: "Set DNS policy for the pod. Used with hostNetwork." },
  { value: "c", label: "hostNetwork", description: "Use the host's network namespace." },
  { value: "d", label: "paused", description: undefined },
];
const found = (query: string) => filterDescribed(items, query).map((i) => i.label);

describe("filterDescribed", () => {
  it("returns everything, in order, for an empty query", () => {
    expect(found("  ")).toEqual(["hostname", "dnsPolicy", "hostNetwork", "paused"]);
  });

  it("matches names and descriptions, those matching by name first, ignoring case and width", () => {
    expect(found("network")).toEqual(["hostNetwork", "dnsPolicy"]);
    expect(found("ＨＯＳＴ")).toEqual(["hostname", "hostNetwork", "dnsPolicy"]);
  });

  it("needs every word, in the name or the description", () => {
    expect(found("dns hostnetwork")).toEqual(["dnsPolicy"]);
    expect(found("network missing")).toEqual([]);
  });

  it("finds an item without a description by its name", () => {
    expect(found("paus")).toEqual(["paused"]);
  });
});
