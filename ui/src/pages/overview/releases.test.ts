import { create, type MessageInitShape } from "@bufbuild/protobuf";
import type { ComboboxParsedItemGroup } from "@mantine/core";
import { describe, expect, it } from "vitest";
import { SourceReleasesSchema } from "../../gen/ui/v1/release_pb";
import {
  describeReleaseList,
  filterReleases,
  releaseOptions,
  releaseProblems,
  releasesFor,
  releasesOf,
} from "./releases";

const source = (s: MessageInitShape<typeof SourceReleasesSchema>) => create(SourceReleasesSchema, s);
const kubernetes = source({
  source: "kubernetes",
  components: ["kube-proxy"],
  releases: [
    { tag: "v1.38.0", line: "1.38" },
    { tag: "v1.37.4", line: "1.37" },
    { tag: "v1.37.3", line: "1.37" },
  ],
});

describe("releases", () => {
  it("finds the releases by component and by source", () => {
    expect(releasesFor([kubernetes], "kube-proxy")).toBe(kubernetes.releases);
    expect(releasesFor([kubernetes], "etcd")).toEqual([]);
    expect(releasesOf([kubernetes], "kubernetes")).toBe(kubernetes);
    expect(releasesOf([kubernetes], "etcd")).toBeUndefined();
  });

  it("groups the releases by the minor version in their order", () => {
    expect(releaseOptions(kubernetes.releases)).toEqual([
      { group: "1.38", items: ["v1.38.0"] },
      { group: "1.37", items: ["v1.37.4", "v1.37.3"] },
    ]);
  });

  it("filters by what is typed, but shows everything while a listed release is in the input", () => {
    const options: ComboboxParsedItemGroup[] = releaseOptions(kubernetes.releases).map(({ group, items }) => ({
      group,
      items: items.map((tag) => ({ value: tag, label: tag })),
    }));
    const shown = (search: string) =>
      filterReleases({ options, search, limit: Infinity }).flatMap((o) =>
        "group" in o ? [o.group, ...o.items.map((i) => i.value)] : [],
      );
    const all = ["1.38", "v1.38.0", "1.37", "v1.37.4", "v1.37.3"];
    expect(shown("")).toEqual(all);
    expect(shown("v1.37.4")).toEqual(all);
    expect(shown(" 1.37")).toEqual(["1.37", "v1.37.4", "v1.37.3"]);
    expect(shown("7.3")).toEqual(["1.37", "v1.37.3"]);
    expect(shown("release-1.37")).toEqual([]);
  });

  it("says when there is no list yet, and which sources could not be checked", () => {
    expect(describeReleaseList(undefined, 24)).toContain("まだ GitHub に確かめられていません");
    expect(describeReleaseList(kubernetes, 24)).toContain("まだ GitHub に確かめられていません");
    expect(releaseProblems([kubernetes, source({ source: "etcd", problem: "no route" })])).toEqual([
      { text: "etcd の一覧は出せません。バージョンを書けば、起動を試せます。", detail: "no route" },
    ]);
    // 確かめられなかったときは、いつの一覧かを知らせのほうに書くので、「確かめました」とは書かない。
    const checked = source({ source: "kubernetes", checkedAt: { seconds: 1n }, problem: "no route" });
    expect(describeReleaseList(checked, 24)).not.toContain("確かめました");
    expect(releaseProblems([checked])[0]?.text).toMatch(/^Kubernetes の一覧は、.* に確かめたものです。/);
  });
});
