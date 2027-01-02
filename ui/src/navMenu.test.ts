import { describe, expect, it } from "vitest";
import { activeNavItem, navAreaOf, navGroups, navItems, nextReturnGoal } from "./navMenu";

describe("navGroups", () => {
  it("splits the menu into the goal and the cluster, in that order", () => {
    expect(navGroups.map((g) => g.label)).toEqual(["ゴール", "クラスタ"]);
    expect(navItems.map((i) => i.to)).toEqual(navGroups.flatMap((g) => g.items.map((i) => i.to)));
  });
});

describe("activeNavItem", () => {
  it("picks the item whose page or its descendants is open", () => {
    expect(activeNavItem("/traces")).toBe("/traces");
    expect(activeNavItem("/traces/t1/steps/s1")).toBe("/traces");
    expect(activeNavItem("/detailed-functions")).toBe("/detailed-functions");
    expect(activeNavItem("/features")).toBe("/features");
    expect(activeNavItem("/disk")).toBe("/disk");
    expect(activeNavItem("/settings")).toBe("/settings");
  });

  it("picks the overview for pages that no other item covers", () => {
    expect(activeNavItem("/")).toBe("/");
    expect(activeNavItem("/components/etcd/settings")).toBe("/");
    expect(activeNavItem("/tracesx")).toBe("/");
  });

  it("has the breakpoints and the snapshots in the goal group", () => {
    const goal = navGroups.find((g) => g.area === "goal")?.items.map((i) => i.label);
    expect(goal).toContain("ブレークポイント");
    expect(goal).toContain("スナップショット");
    expect(activeNavItem("/breakpoints")).toBe("/breakpoints");
    expect(activeNavItem("/snapshots")).toBe("/snapshots");
    expect(activeNavItem("/snapshots/captures/c1")).toBe("/snapshots");
    expect(activeNavItem("/snapshotsx")).toBe("/");
  });

  it("selects no item on the developer pages", () => {
    expect(activeNavItem("/dev/components")).toBeUndefined();
    expect(activeNavItem("/dev")).toBeUndefined();
    expect(activeNavItem("/devices")).toBe("/");
  });
});

describe("navAreaOf", () => {
  it("puts the pages for reading a goal in the goal and the overview and components in the cluster", () => {
    expect(navAreaOf("/traces/t1/read/s1")).toBe("goal");
    expect(navAreaOf("/submit")).toBe("goal");
    expect(navAreaOf("/breakpoints")).toBe("goal");
    expect(navAreaOf("/snapshots/s1/etcd")).toBe("goal");
    expect(navAreaOf("/")).toBe("cluster");
    expect(navAreaOf("/features")).toBe("cluster");
    expect(navAreaOf("/disk")).toBe("cluster");
    expect(navAreaOf("/components/etcd/probes")).toBe("cluster");
    expect(navAreaOf("/dev/components")).toBeUndefined();
  });
});

describe("nextReturnGoal", () => {
  const read = { to: "/traces/t1/read/s1?panel=values", label: "ステップ s1 を読む" };

  it("remembers the page of the goal that is open", () => {
    expect(nextReturnGoal(undefined, "/traces/t1/read/s1", read)).toBe(read);
    const trace = { to: "/traces/t1", label: "トレース t1 を読む" };
    expect(nextReturnGoal(read, "/traces/t1", trace)).toBe(trace);
  });

  it("keeps the goal while a cluster or developer page is open", () => {
    expect(nextReturnGoal(read, "/components/etcd", { to: "/components/etcd", label: "etcd を調べる" })).toBe(read);
    expect(nextReturnGoal(read, "/dev/components", { to: "/dev/components", label: "部品の一覧を見る" })).toBe(read);
    expect(nextReturnGoal(undefined, "/", { to: "/", label: "クラスタの様子を見る" })).toBeUndefined();
  });

  it("returns the same goal when nothing changed, so the remembered one is not replaced", () => {
    expect(nextReturnGoal(read, "/traces/t1/read/s1", { ...read })).toBe(read);
  });
});
