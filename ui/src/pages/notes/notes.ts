import { create, equals } from "@bufbuild/protobuf";
import { Code } from "@connectrpc/connect";
import { failureNotice, type FailureNotice } from "../../api/failure";
import { shortFunction } from "../../api/functionName";
import { NoteLinkSchema, type Goal, type Note, type NoteLink } from "../../gen/ui/v1/ui_pb";
import { parseMarkdown, type Block } from "../explain/markdown";
import { goalUrl } from "../goal/goals";
import { readUrl } from "../read/readView";

/* メモの表示と絞り込み（docs/decisions/0043-notes.md）。メモは本文と、付いている先の並びを持つ。 */

/** メモの付いている先の種類。none は、どこにも付いていないこと。 */
export type NoteKind = "goal" | "subgoal" | "step" | "code" | "none";

/** 絞り込みの選択肢。all はすべて。 */
export const noteKinds: readonly { value: NoteKind | "all"; label: string }[] = [
  { value: "all", label: "すべて" },
  { value: "goal", label: "ゴール" },
  { value: "subgoal", label: "サブゴール" },
  { value: "step", label: "トレースのステップ" },
  { value: "code", label: "ソースコード" },
  { value: "none", label: "付いていない" },
];

export const goalLink = (goalId: string): NoteLink =>
  create(NoteLinkSchema, { target: { case: "goal", value: { goalId } } });

export const subgoalLink = (goalId: string, subgoalId: string): NoteLink =>
  create(NoteLinkSchema, { target: { case: "subgoal", value: { goalId, subgoalId } } });

export const sameLink = (a: NoteLink, b: NoteLink) => equals(NoteLinkSchema, a, b);

/** link に付いているメモ。並びは notes のまま。 */
export function notesAt(notes: readonly Note[], link: NoteLink): Note[] {
  return notes.filter((n) => n.links.some((l) => sameLink(l, link)));
}

/** 付いている先1つの表示。to がなければ、開くページがない。 */
export interface LinkView {
  text: string;
  to?: string;
}

/** 付いている先の名前と、そのページ。消えたゴールやサブゴールは、そのことを書く。goals が undefined なら、ゴールをまだ読んでいない。 */
export function linkView({ target }: NoteLink, goals: readonly Goal[] | undefined): LinkView {
  switch (target.case) {
    case "goal": {
      const { goalId } = target.value;
      return goalView(goalId, goals, (g) => `ゴール「${g.title}」`);
    }
    case "subgoal": {
      const { goalId, subgoalId } = target.value;
      return goalView(goalId, goals, (g) => {
        const sub = g.subgoals.find((s) => s.id === subgoalId);
        return sub ? `サブゴール「${sub.title}」（ゴール「${g.title}」）` : `ゴール「${g.title}」の、消したサブゴール`;
      });
    }
    case "step": {
      const { traceId, stepId } = target.value;
      return { text: `トレース ${traceId} のステップ ${stepId}`, to: readUrl(traceId, stepId) };
    }
    case "code": {
      const { source, commit, ref, file, line, function: fn } = target.value;
      const name = fn === "" ? "" : ` ${shortFunction(fn)}`;
      return { text: `${source} ${ref || commit.slice(0, 12)} の ${file}:${line}${name}` };
    }
    default:
      return { text: "このツールが知らない先" };
  }
}

function goalView(id: string, goals: readonly Goal[] | undefined, text: (g: Goal) => string): LinkView {
  const goal = goals?.find((g) => g.id === id);
  if (goal) {
    return { text: text(goal), to: goalUrl(id) };
  }
  return { text: goals === undefined ? `ゴール ${id}` : `見つからないゴール ${id}` };
}

/** メモの一覧の絞り込み。query は、空白で区切った語をすべて含むもの。ref は、ソースコードに付けたときのバージョンの名前（空ならどれでも）。 */
export interface NoteFilter {
  query: string;
  kind: NoteKind | "all";
  ref: string;
}

export const noFilter: NoteFilter = { query: "", kind: "all", ref: "" };

/** filter に当てはまるメモ。本文と、付いている先の名前（パスと関数を含む）から、大文字と小文字を区別せずに探す。 */
export function filterNotes(
  notes: readonly Note[],
  { query, kind, ref }: NoteFilter,
  goals: readonly Goal[] | undefined,
): Note[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  return notes.filter((n) => {
    if (kind === "none" ? n.links.length > 0 : kind !== "all" && !n.links.some((l) => l.target.case === kind)) {
      return false;
    }
    if (ref !== "" && !n.links.some((l) => l.target.case === "code" && l.target.value.ref === ref)) {
      return false;
    }
    const text = [n.body, ...n.links.map((l) => linkView(l, goals).text)].join("\n").toLowerCase();
    return words.every((w) => text.includes(w));
  });
}

/** ソースコードに付いているメモのバージョンの名前を、重ねずに並べたもの。 */
export function noteRefs(notes: readonly Note[]): string[] {
  const refs = notes.flatMap((n) =>
    n.links.flatMap((l) => (l.target.case === "code" && l.target.value.ref !== "" ? [l.target.value.ref] : [])),
  );
  return [...new Set(refs)].sort((a, b) => a.localeCompare(b, "en", { numeric: true }));
}

/** 本文を Markdown として読んだもの。見出しの ID は、同じページに並ぶほかのメモと重なるので付けない。 */
export function noteBlocks(body: string): Block[] {
  return parseMarkdown(body).map((b) => (b.type === "heading" ? { ...b, id: "" } : b));
}

/** メモの操作 action（例: メモの保存）に失敗したときの文。conflict は、ほかのタブが先に書き換えていたときに次にすること。 */
export function describeNoteError(action: string, err: unknown, conflict?: string): FailureNotice {
  return failureNotice(action, err, {
    [Code.Aborted]: `ほかのタブで先に書き換えられています。いまの中身を読み直しました。${conflict ?? "もう一度試してください"}`,
    [Code.FailedPrecondition]: "メモを残す場所がない起動のしかたです",
    [Code.InvalidArgument]: "本文が空か、付いている先が正しくありません",
    [Code.NotFound]: "メモが見つかりません。すでに消えているかもしれません",
  });
}
