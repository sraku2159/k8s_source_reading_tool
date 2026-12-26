import type { ComboboxItemGroup, ComboboxParsedItemGroup, OptionsFilter } from "@mantine/core";
import { formatDateTime } from "../../api/timestamp";
import type { Release, SourceReleases } from "../../gen/ui/v1/release_pb";
import { writtenPins, type ComponentPins } from "./componentPins";
import { kubernetesSource } from "./kubernetesVersion";

/** コンポーネント component のビルドに使うソースの正式リリース（新しいものから順）。一覧がなければ空。 */
export function releasesFor(sources: readonly SourceReleases[], component: string): readonly Release[] {
  return sources.find((s) => s.components.includes(component))?.releases ?? [];
}

/** ソース source の正式リリースの一覧。なければ undefined。 */
export function releasesOf(sources: readonly SourceReleases[], source: string): SourceReleases | undefined {
  return sources.find((s) => s.source === source);
}

/** 選ぶ一覧に出す形。マイナーバージョンごとにまとめ、順は releases のまま（新しいものから）にする。 */
export function releaseOptions(releases: readonly Release[]): ComboboxItemGroup<string>[] {
  const groups = new Map<string, string[]>();
  for (const { tag, line } of releases) {
    groups.set(line, [...(groups.get(line) ?? []), tag]);
  }
  return [...groups].map(([line, items]) => ({ group: line, items }));
}

/**
 * 入力した文字を含むものだけに絞る。入力が一覧のどれかと同じなら絞らない（最後に起動したバージョンが入ったままの入力を開いた
 * とき、そのバージョンしか選べなくなるため）。
 */
export const filterReleases: OptionsFilter = ({ options, search }) => {
  const typed = search.trim();
  const groups = options.filter((o): o is ComboboxParsedItemGroup => "group" in o);
  if (groups.some((g) => g.items.some((i) => i.value === typed))) {
    return groups;
  }
  return groups
    .map((g) => ({ ...g, items: g.items.filter((i) => i.value.includes(typed)) }))
    .filter((g) => g.items.length > 0);
};

/**
 * 一覧がどういうものかの説明。checkHours は、求められなくても確かめ直すまでの時間、stale は、一覧を読み直せず、前に読んだものを
 * 出していること。確かめるのに失敗したときは、いつの一覧かを releaseProblems が書くので、ここでは「確かめました」と書かない。
 */
export function describeReleaseList(list: SourceReleases | undefined, checkHours: number, stale = false): string {
  if (list?.checkedAt === undefined) {
    return list?.problem
      ? ""
      : "正式リリースの一覧は、まだ GitHub に確かめられていません。バージョンを書けば起動できます。";
  }
  const what = "一覧は、GitHub のタグのうち正式リリース（alpha、beta、rc を除く）です。";
  if (list.problem !== "") {
    return what;
  }
  const checkedAt = formatDateTime(list.checkedAt);
  return stale
    ? `${what}出しているのは、${checkedAt} の時点のものです。`
    : `${what}${checkedAt} に確かめました。${checkHours} 時間たつと、この画面を開いたときに確かめ直します。`;
}

/** 文に書くときのソースの名前。Kubernetes だけは、画面のほかの文と同じ書き方にする。 */
const sourceLabel = (source: string) => (source === kubernetesSource ? "Kubernetes" : source);

/**
 * 起動に使うバージョンのうち、ツールの定義を確かめた範囲の外にある正式リリースの知らせ。なければ undefined。version は全体の、pins は
 * コンポーネントごとのバージョン。一覧にないもの（ブランチやコミット）は、範囲の外かが分からないので入れない。
 */
export function describeUnchecked(
  sources: readonly SourceReleases[],
  { version, pins }: { version: string; pins: ComponentPins },
): string | undefined {
  const planned = [
    { source: releasesOf(sources, kubernetesSource), ref: version.trim() },
    ...Object.entries(writtenPins(pins)).map(([name, ref]) => ({
      source: sources.find((s) => s.components.includes(name)),
      ref,
    })),
  ];
  const texts = planned.flatMap(({ source, ref }) =>
    source?.releases.some((r) => r.tag === ref && r.unchecked)
      ? [
          `${sourceLabel(source.source)} ${ref}（確かめたのは ${source.checkedOldest} から ${source.checkedNewest} まで）`,
        ]
      : [],
  );
  return texts.length === 0 ? undefined : [...new Set(texts)].join("、");
}

/** 確かめられなかったソースごとの、いま出している一覧の説明と、元のエラー（英語のことがある）。なければ空。 */
export function releaseProblems(sources: readonly SourceReleases[]): { text: string; detail: string }[] {
  return sources
    .filter((s) => s.problem !== "")
    .map(({ source, checkedAt, problem }) => ({
      text:
        checkedAt === undefined
          ? `${sourceLabel(source)} の一覧は出せません。バージョンを書けば、起動を試せます。`
          : `${sourceLabel(source)} の一覧は、${formatDateTime(checkedAt)} に確かめたものです。そのあとに出たリリースは入っていません。`,
      detail: problem,
    }));
}
