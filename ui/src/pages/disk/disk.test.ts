import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { DiskEntrySchema, GetBuildSpaceResponseSchema } from "../../gen/ui/v1/ui_pb";
import { describeBuildSpace, diskKindInfo, diskVersionName, groupByKind, usedPercent } from "./disk";

const gib = 1n << 30n;

describe("groupByKind", () => {
  it("sums the entries of a kind and puts the largest first", () => {
    const entry = (kind: string, name: string, bytes: bigint) => create(DiskEntrySchema, { kind, name, bytes });
    const rows = groupByKind([entry("go", "1.24.6", 2n), entry("traces", "", 5n), entry("go", "1.23.0", 4n)]);
    expect(rows.map((r) => [r.kind, r.bytes, r.items.map((i) => i.name)])).toEqual([
      ["go", 6n, ["1.23.0", "1.24.6"]],
      ["traces", 5n, [""]],
    ]);
  });
});

describe("diskVersionName", () => {
  it("uses the tags, and the head of the commit without a tag", () => {
    const commit = "0123456789abcdef";
    expect(diskVersionName({ tags: ["v1.36.0"], commit })).toBe("v1.36.0");
    expect(diskVersionName({ tags: [], commit })).toBe("0123456789ab");
  });
});

describe("diskKindInfo", () => {
  it("shows an unknown kind as it is", () => {
    expect(diskKindInfo("go").label).toBe("Go");
    expect(diskKindInfo("new-kind").label).toBe("new-kind");
  });
});

describe("usedPercent", () => {
  it("does not divide by zero", () => {
    expect(usedPercent(200n, 50n)).toBe(75);
    expect(usedPercent(0n, 0n)).toBe(0);
  });
});

describe("describeBuildSpace", () => {
  const space = (freeBytes: bigint, short: boolean) =>
    create(GetBuildSpaceResponseSchema, {
      space: { totalBytes: 100n * gib, freeBytes },
      estimates: [
        { source: "etcd", bytes: gib, measured: true },
        { source: "kubernetes", bytes: 4n * gib },
      ],
      neededBytes: 5n * gib,
      short,
    });

  it("says how much a new version needs, and where the numbers come from", () => {
    const { text, shortage } = describeBuildSpace(space(20n * gib, false));
    expect(text).toContain("空きは 20.0 GiB");
    expect(text).toContain("1つにつき、約 5.0 GiB");
    expect(text).toContain("etcd 1.0 GiB（前にビルドしたときの大きさ）、kubernetes 4.0 GiB（参考値）");
    expect(shortage).toBeUndefined();
  });

  it("says how much is missing", () => {
    expect(describeBuildSpace(space(2n * gib, true)).shortage).toBe("約 3.0 GiB 足りません。");
  });
});
