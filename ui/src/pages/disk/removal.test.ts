import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { DiskVersionSchema } from "../../gen/ui/v1/ui_pb";
import { planRemoval, versionKey, whyKept } from "./removal";

const version = (commit: string, keep: string, cacheBytes = 30n) =>
  create(DiskVersionSchema, { source: "kubernetes", commit, sourceBytes: 10n, cacheBytes, keep });

const versions = [
  version("used", "in-use"),
  version("goal", "goal-source"),
  version("old", ""),
  version("bare", "", 0n),
];
const all = new Set(versions.map(versionKey));
const removed = (withSource: boolean) =>
  planRemoval(versions, all, withSource).removals.map((r) => `${r.kind} ${r.commit}`);

describe("planRemoval", () => {
  it("removes only build caches unless the sources are asked for too", () => {
    expect(removed(false)).toEqual(["build-cache goal", "build-cache old"]);
    expect(planRemoval(versions, all, false).bytes).toBe(60n);
  });

  it("keeps the source of a goal, and says why", () => {
    expect(removed(true)).toEqual(["build-cache goal", "source old", "source bare"]);
    const plan = planRemoval(versions, all, true);
    expect(plan.bytes).toBe(30n + 40n + 10n);
    expect(plan.items.map((i) => i.note !== undefined)).toEqual([true, false, false]);
  });

  it("keeps the source while a goal or a trace is unreadable, and says why", () => {
    const held = [version("held", "unreadable")];
    const { removals, items } = planRemoval(held, new Set(held.map(versionKey)), true);
    expect(removals.map((r) => `${r.kind} ${r.commit}`)).toEqual(["build-cache held"]);
    expect(items[0]?.note).toContain("読めないゴールかトレースがあり");
  });

  it("lists a version with nothing to remove, and never one that is in use", () => {
    const { items } = planRemoval(versions, all, false);
    expect(items.map((i) => [i.version.commit, i.removal !== undefined])).toEqual([
      ["goal", true],
      ["old", true],
      ["bare", false],
    ]);
  });

  it("removes nothing that was not chosen", () => {
    expect(planRemoval(versions, new Set(["kubernetes/old"]), true).removals).toEqual([
      { kind: "source", source: "kubernetes", commit: "old" },
    ]);
    expect(planRemoval(versions, new Set(), true).items).toEqual([]);
  });
});

describe("whyKept", () => {
  it("keeps a version for a reason it does not know", () => {
    expect(whyKept("")).toBeUndefined();
    expect(whyKept("goal-source")).toBeUndefined();
    expect(whyKept("in-use")).toContain("消せません");
    expect(whyKept("something-new")).toContain("消せません");
  });
});
