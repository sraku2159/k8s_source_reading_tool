import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { SourceEditAuthor, type SourceEdit, type TraceSummary } from "../../gen/ui/v1/ui_pb";
import { sortNewestFirst } from "../trace/traceList";

/** トレースを取った版と、その版で取ったトレース（送信した時刻の新しい順）。 */
export interface TracedVersion {
  edit: SourceEdit;
  traces: TraceSummary[];
}

/**
 * 版の一覧の並び（docs/decisions/0029-source-edit-versions.md の「版が何百もたまったときの一覧の見せ方」の案3）。
 * traced はトレースを取った版、untraced はトレースを取っていない版で、どちらも版を作った時刻の新しい順。
 */
export interface VersionGroups {
  traced: TracedVersion[];
  untraced: SourceEdit[];
}

const nanos = (t: Timestamp | undefined): bigint | undefined =>
  t === undefined ? undefined : t.seconds * 1_000_000_000n + BigInt(t.nanos);

/** 版を作った時刻の新しいものから順に並べた、新しい配列を返す。同じ時刻は元の順を保ち、時刻のないものは最後に置く。 */
export function sortEditsNewestFirst(edits: readonly SourceEdit[]): SourceEdit[] {
  return edits.toSorted((a, b) => {
    const ka = nanos(a.createdAt);
    const kb = nanos(b.createdAt);
    if (ka === kb) {
      return 0;
    }
    if (ka === undefined) {
      return 1;
    }
    if (kb === undefined) {
      return -1;
    }
    return kb > ka ? 1 : -1;
  });
}

/**
 * component の版 edits を、traces のうちその版で動いたトレース（TraceSummary.edits の component の版が一致するもの）が
 * あるかどうかで分ける。トレースのない版は untraced に入れる。
 */
export function groupVersions(
  component: string,
  edits: readonly SourceEdit[],
  traces: readonly TraceSummary[],
): VersionGroups {
  const byVersion = traces.reduce((m, t) => {
    const version = t.edits[component];
    return version === undefined ? m : m.set(version, [...(m.get(version) ?? []), t]);
  }, new Map<string, TraceSummary[]>());
  const sorted = sortEditsNewestFirst(edits);
  return {
    traced: sorted.flatMap((edit) => {
      const ts = byVersion.get(edit.id);
      return ts ? [{ edit, traces: sortNewestFirst(ts) }] : [];
    }),
    untraced: sorted.filter((edit) => !byVersion.has(edit.id)),
  };
}

/** traces のどれかで書き換えの版を重ねていたコンポーネントの名前を、名前の順に重ねずに返す。 */
export function editedComponents(traces: readonly TraceSummary[]): string[] {
  return [...new Set(traces.flatMap((t) => Object.keys(t.edits)))].toSorted();
}

/** コンポーネント1つの、トレースを取った版。 */
export interface ComponentVersions {
  component: string;
  versions: TracedVersion[];
}

/**
 * ゴールに結んだトレース traces で動いた版を、コンポーネントごとに返す（docs/decisions/0029-source-edit-versions.md の案3の
 * 「ゴールのページでは、そのゴールに結んだトレースの版だけを出す」）。editsOf はコンポーネントの版の一覧（ListSourceEdits）で、
 * そこにない版は出さない。トレースを取った版のないコンポーネントは返さない。
 */
export function goalVersions(
  traces: readonly TraceSummary[],
  editsOf: (component: string) => readonly SourceEdit[],
): ComponentVersions[] {
  return editedComponents(traces).flatMap((component) => {
    const versions = groupVersions(component, editsOf(component), traces).traced;
    return versions.length === 0 ? [] : [{ component, versions }];
  });
}

const authorLabels: Record<SourceEditAuthor, string> = {
  [SourceEditAuthor.UNSPECIFIED]: "",
  [SourceEditAuthor.HUMAN]: "人",
  [SourceEditAuthor.AGENT]: "エージェント",
};

/** 版を作ったのが人かエージェントかの表示名。分からなければ空。 */
export function authorLabel(author: SourceEditAuthor): string {
  return authorLabels[author] ?? "";
}

/** 版の ID の頭の部分（画面で版を見分けるのに使う）。ID は中身のハッシュなので、頭の 12 文字で十分に見分けられる。 */
export function shortVersionId(id: string): string {
  return id.slice(0, 12);
}

/** 1つの版に添えるトレースのリンクの数のデフォルト。残りは「残りのトレースも出す」で開く。 */
export const tracesShownFirst = 5;
