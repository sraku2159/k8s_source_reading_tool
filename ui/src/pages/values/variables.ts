import { Space, ValueDoubt, type FrameValues, type Value } from "../../gen/common/v1/common_pb";
import { describeValueType, hasUnreadContent } from "../trace/stepValues";

/*
 * 変数の一覧（デバッガの Variables のような表示）のビューモデル。値（common.v1.Value）から、1行に出す名前、短い型の名前、
 * 中身の要約、読めたかどうかを計算する。React に依存しない純粋な関数だけを置く。
 */

/** 変数のまとまりの種類。results（戻り値）は、エージェントが戻り値を記録するようになったら frameVariableGroups で足す。 */
export type VariableGroupKind = "args" | "locals" | "results";

/** まとまりの見出し（一覧の読み上げの名前にも使う）。 */
export const variableGroupLabels: Record<VariableGroupKind, string> = {
  args: "引数",
  locals: "ローカル変数",
  results: "戻り値",
};

/** 1つのフレームの、変数のまとまり1つ。 */
export interface VariableGroup {
  kind: VariableGroupKind;
  label: string;
  values: readonly Value[];
}

/**
 * フレームの変数を、引数、ローカル変数の順のまとまりにする。空のまとまりは入れない。
 * 戻り値を記録するようになったら、ここで results のまとまりを足す（FrameValues に戻り値の項目ができたとき）。
 */
export function frameVariableGroups(values: Pick<FrameValues, "args" | "locals">): VariableGroup[] {
  const groups: VariableGroup[] = [
    { kind: "args", label: variableGroupLabels.args, values: values.args },
    { kind: "locals", label: variableGroupLabels.locals, values: values.locals },
  ];
  return groups.filter((g) => g.values.length > 0);
}

/** 値を出すが、代入する前の値かもしれない理由。 */
const doubtReasons: Readonly<Partial<Record<ValueDoubt, string>>> = {
  [ValueDoubt.NO_SOURCE]:
    "代入する前の値かもしれません。このバイナリのデバッグ情報だけでは、代入が済んでいるかを決められず、ソースも読めませんでした。",
  [ValueDoubt.SAME_NAME]:
    "代入する前の値かもしれません。この関数には同じ名前の変数が2つ以上あり、どの変数の値かを、このバイナリのデバッグ情報から決められません。",
};

/**
 * 値が置かれている空間。core の値（domain.Value）の Space と PointsTo に合わせる（実験 0027、#555）。値（common.v1.Value）の
 * space と points_to から行に付ける（variablePlace）。分からない空間（proto の SPACE_UNSPECIFIED、古い記録）は undefined にする。
 *
 * - register: 変数そのものがレジスタにある
 * - stack: その goroutine のスタック
 * - heap: ヒープ
 * - data: 初期値のあるグローバル変数（.data、.noptrdata）
 * - bss: 初期値のないグローバル変数（.bss、.noptrbss）
 * - rodata: 読み出し専用のデータ
 * - text: コード
 * - other: そのほか（mmap、C のメモリ）
 */
export type VariableSpace = "register" | "stack" | "heap" | "data" | "bss" | "rodata" | "text" | "other";

/** 空間のバッジの文字。 */
export const variableSpaceLabels: Record<VariableSpace, string> = {
  register: "レジスタ",
  stack: "スタック",
  heap: "ヒープ",
  data: "data",
  bss: "BSS",
  rodata: "rodata",
  text: "コード",
  other: "そのほか",
};

/** 1行の変数が置かれている空間と番地、指す先の空間。core の値の Space、Address、PointsTo に対応する。 */
export interface VariablePlace {
  /** この値そのものがある空間。 */
  space?: VariableSpace;
  /** この値の番地（`0xc000…` の形）。レジスタにあるときと、分からないときは undefined。 */
  address?: string;
  /** ポインタ、スライス、文字列、map、チャネル、関数、interface の値が指す先の空間。 */
  pointsTo?: VariableSpace;
}

/** proto の空間から行の空間への対応。SPACE_UNSPECIFIED（分からない、古い記録）は載せず、undefined にする。 */
const spaceOfProto: Readonly<Partial<Record<Space, VariableSpace>>> = {
  [Space.REGISTER]: "register",
  [Space.STACK]: "stack",
  [Space.HEAP]: "heap",
  [Space.DATA]: "data",
  [Space.BSS]: "bss",
  [Space.RODATA]: "rodata",
  [Space.TEXT]: "text",
  [Space.OTHER]: "other",
};

/** 値の space、address、points_to から、行の空間と番地、指す先の空間を作る。番地が 0 のとき（レジスタ、分からない）は付けない。 */
export function variablePlace(value: Value): VariablePlace {
  const space = spaceOfProto[value.space];
  const pointsTo = spaceOfProto[value.pointsTo];
  return {
    ...(space && { space }),
    ...(value.address !== 0n && { address: `0x${value.address.toString(16)}` }),
    ...(pointsTo && { pointsTo }),
  };
}

/** 空間のバッジ1つ。label はバッジの文字、title はマウスを置いたときに出す説明。 */
export interface SpaceBadge {
  kind: "space" | "pointsTo";
  label: string;
  title: string;
}

/**
 * 行に出す空間のバッジ。この値がある空間、指す先の空間の順に並べる。分からない空間のバッジは出さない。
 * 指す先のバッジは、要約の「→」と同じ向きの記号で始める。
 */
export function spaceBadges({ space, address, pointsTo }: VariablePlace): SpaceBadge[] {
  const badges: SpaceBadge[] = [];
  if (space) {
    const label = variableSpaceLabels[space];
    badges.push({
      kind: "space",
      label,
      title: address ? `この値がある空間: ${label}（番地 ${address}）` : `この値がある空間: ${label}`,
    });
  }
  if (pointsTo) {
    const label = variableSpaceLabels[pointsTo];
    badges.push({ kind: "pointsTo", label: `→ ${label}`, title: `指す先の空間: ${label}` });
  }
  return badges;
}

/**
 * 型の名前から、パッケージのパスを除く。修飾された名前は、パスの最後の要素（パッケージの名前）と型の名前だけを残す
 * （例: `*k8s.io/api/core/v1.Pod` → `*v1.Pod`）。Go のソースで書くときと同じ形なので、同じ名前の型があっても
 * どのパッケージの型かが分かる。型の名前の中のどこにあっても同じに扱う（型引数、map のキーと要素、func の引数と結果、
 * チャネルの要素、interface の値の型のかっこの中）。
 *
 * パスの要素は、英数字、`_`、`.`、`-`、`~`、`%` からなり、`/` で区切られる。`/` を含む連なりの、最後の `/` までを除く。
 * パスに `/` のないパッケージ（`context.Context`、`main.T`）は、そのまま残る。
 */
export function shortTypeName(type: string): string {
  return type.replace(packagePathPrefix, "");
}

/** 型の名前の中の、パッケージのパスの最後の `/` までの部分（例: `k8s.io/api/core/`）。 */
const packagePathPrefix = /(?:[\w.~%-]+\/)+/g;

/** 1行の要約の長さの上限（文字数）。超えた分は「…」にする。 */
export const maxSummaryLength = 80;

/** 構造体の要約に出すフィールドの名前の数。 */
const summaryFieldCount = 3;

/** 中身の要約に出す、読めなかった値の文字。 */
const unreadableSummary = "読めません";

/** 記録したときに中身を読まなかった値の要約の文字。 */
const notReadSummary = "読んでいません";

/**
 * 記録したときに中身を読まなかった理由。記録した値は記録のあとからは読めないので、スナップショットかブレークポイントで
 * 開くよう伝える（docs/requirements.md の「詳しく記録する関数」）。
 */
export const notReadReason = "記録したときには中身を読んでいません。スナップショットかブレークポイントで開けます。";

/** 行の状態。read は読めた値、unreadable は読めなかった値、notRead は記録したときに中身を読まなかった値。 */
export type VariableState = "read" | "unreadable" | "notRead";

/** 変数の一覧の1行。 */
export interface VariableRow {
  name: string;
  /** 短い型の名前（shortTypeName）。 */
  type: string;
  /** パッケージのパスを含む型の名前（title に出す）。 */
  fullType: string;
  /** 中身の要約（summarizeValue）。 */
  summary: string;
  /** 値の元の1行の文字（title に出す）。 */
  fullText: string;
  state: VariableState;
  /** 読めなかった理由。state が read のときは空。 */
  reason: string;
  /** 代入する前の値かもしれない理由。確かな値では空。 */
  doubt: string;
  /** 子の値（フィールド、ポインタの先など）があり、開けるか。 */
  expandable: boolean;
  /** まだ読んでいない中身があり、開くと読みに行くか。 */
  loadable: boolean;
  /** 置かれている空間と番地、指す先の空間。分からなければ空で、バッジを出さない。 */
  place: VariablePlace;
}

/**
 * 値から行を作る。name は行に出す名前（子の値は childEntries で決める）。canLoad は、まだ読んでいない中身を
 * あとから読めるか（スナップショットとブレークポイント）。読めないなら、中身を読まなかった値として出す。
 */
export function variableRow(value: Value, name: string, canLoad: boolean): VariableRow {
  const fullType = describeValueType(value);
  const unread = hasUnreadContent(value);
  const base = {
    name,
    type: shortTypeName(fullType),
    fullType,
    fullText: value.text,
    doubt: doubtReasons[value.doubt] ?? "",
    expandable: value.children.length > 0 || (unread && canLoad),
    loadable: unread && canLoad,
    place: variablePlace(value),
  };
  if (value.unreadable !== "") {
    return { ...base, summary: unreadableSummary, state: "unreadable", reason: value.unreadable };
  }
  if (isNotReadText(value)) {
    return { ...base, summary: notReadSummary, state: "notRead", reason: notReadReason };
  }
  const summary = summarizeValue(value);
  if (unread && !canLoad) {
    return { ...base, summary, state: "notRead", reason: notReadReason };
  }
  if (summary === unreadFieldsSummary && !base.expandable) {
    // 構造体のフィールドを記録しておらず、あとから読む手がかり（ref）もない。開けないので、読んでいない値として出す。
    return { ...base, summary, state: "notRead", reason: canLoad ? fieldsNotKeptReason : notReadReason };
  }
  return { ...base, summary, state: "read", reason: "" };
}

/** 行で押すと出せる理由の種類。summary は値を読めなかったか読んでいない理由、doubt は代入する前の値かもしれない理由。 */
export type ReasonKind = "summary" | "doubt";

/** 行で押すと出せる理由1つ。 */
export interface RowReason {
  kind: ReasonKind;
  /** ボタンと、開いた理由の、読み上げの名前。 */
  label: string;
  /** ボタンに出す文字。 */
  button: string;
  /** 理由の文。 */
  text: string;
}

/** 行で押すと出せる理由。値を読めて、代入が済んでいると分かる行では空。 */
export function rowReasons({ name, state, summary, reason, doubt }: VariableRow): RowReason[] {
  const reasons: RowReason[] = [];
  if (state === "unreadable") {
    const text = `読めませんでした: ${reason}`;
    reasons.push({ kind: "summary", label: `${name} を読めなかった理由`, button: summary, text });
  } else if (state === "notRead") {
    reasons.push({ kind: "summary", label: `${name} の中身を読んでいない理由`, button: summary, text: reason });
  }
  if (doubt !== "") {
    const label = `${name} が代入する前の値かもしれない理由`;
    reasons.push({ kind: "doubt", label, button: "代入前の可能性", text: doubt });
  }
  return reasons;
}

/** フィールドを読んでいない構造体の要約（summarizeValue）。 */
const unreadFieldsSummary = "{…}";

/** スナップショットやブレークポイントで、構造体のフィールドを読んでおらず、あとから読む手がかりもないときの理由。 */
export const fieldsNotKeptReason = "この値のフィールドは読んでいません。";

/**
 * 記録したときに中身を読まなかった値か。eBPF は、中身を読まなかった文字列、スライス、interface の値の文字を
 * 「(not read)」で終え、子の値を持たせない（internal/adapter/tracer/ebpf/expr/values.go）。構造体やポインタの値の文字は
 * 子の値の文字を含むので、中に「not read)」があっても、子の値を持つ値は読めた値として扱う（#704）。
 */
export function isNotReadText({ text, children }: Pick<Value, "text" | "children">): boolean {
  return children.length === 0 && notReadSuffix.test(text);
}

/** 中身を読まなかった値の文字の終わり（eBPF の「(string len 29, not read)」、「error (not read)」など）。 */
const notReadSuffix = /\bnot read\)$/;

/**
 * 値の中身の短い要約。
 *
 * - nil（ポインタ、スライス、map、interface など）: `nil`
 * - interface: 入っている値の要約
 * - ポインタ: `→ ` と指す先の要約。指す先を読んでいなければ `→ 0xc000`（番地）。子の値が指す先の
 *   フィールドの並びのとき（指す先を名前のない1つの子にまとめていないとき）は、構造体と同じ要約にする
 * - スライス、配列、map: `len=3`
 * - 文字列: 引用符つきのまま、長ければ切る
 * - 構造体: `{TypeMeta, ObjectMeta, Spec, +2}`（はじめのいくつかのフィールドの名前と、残りの数）。
 *   フィールドを読んでいなければ `{…}`（開けなければ、variableRow が読んでいない値として出す）
 * - 数、真偽値、そのほか: 値の文字のまま（頭に型の名前があれば除く）
 */
export function summarizeValue(value: Value): string {
  if (value.unreadable !== "") {
    return unreadableSummary;
  }
  const { text, children } = value;
  if (text === "nil" || text.endsWith(" nil")) {
    return "nil";
  }
  const type = value.concreteType || value.type;
  const [first] = children;
  if (value.concreteType !== "" && children.length === 1 && first) {
    return summarizeValue(first);
  }
  if (type.startsWith("*")) {
    if (first) {
      const target = children.length === 1 && first.name === "" ? summarizeValue(first) : structSummary(children);
      return `→ ${target || "…"}`;
    }
    const address = /0x[0-9a-f]+/.exec(text);
    return address ? `→ ${address[0]}` : "→ …";
  }
  const length = collectionLength(value);
  if (length !== undefined) {
    return `len=${length}`;
  }
  if (type === "string") {
    return truncate(text);
  }
  if (children.length > 0) {
    return structSummary(children);
  }
  if (text.endsWith("}")) {
    return unreadFieldsSummary;
  }
  return truncate(shortTypeName(withoutTypePrefix(text, value.type)));
}

/**
 * スライス、配列、map の長さ。値の文字の「len: N」、型の `[N]`、子の値の数の順に見る。map の子の値はキーと要素が
 * 交互に並ぶ（Delve）ので、半分にする。読みきれなかった分（「...+N more」）も数える。長さのない種類なら undefined。
 */
function collectionLength({ type: declared, concreteType, text, children }: Value): number | undefined {
  const type = concreteType || declared;
  if (type.startsWith("[]")) {
    const len = /\blen: (\d+)/.exec(text);
    return len ? Number(len[1]) : children.length;
  }
  const array = /^\[(\d+)\]/.exec(type);
  if (array) {
    return Number(array[1]);
  }
  if (type.startsWith("map[") && children.length > 0) {
    const more = /\.\.\.\+(\d+) more\]?$/.exec(text);
    return Math.floor(children.length / 2) + (more ? Number(more[1]) : 0);
  }
  return undefined;
}

/** 構造体の要約。名前のない子の値（配列の要素など）なら、数だけを出す。 */
function structSummary(children: readonly Value[]): string {
  if (children.some((c) => c.name === "")) {
    return `len=${children.length}`;
  }
  const names = children.slice(0, summaryFieldCount).map((c) => c.name);
  const rest = children.length - names.length;
  return `{${[...names, ...(rest > 0 ? [`+${rest}`] : [])].join(", ")}}`;
}

/** 値の文字の頭にある型の名前を除く（Delve は一部の値を「型 値」の形で書く）。 */
function withoutTypePrefix(text: string, type: string): string {
  return type !== "" && text.startsWith(`${type} `) ? text.slice(type.length + 1) : text;
}

/** 長い文字を maxSummaryLength で切る。引用符で始まる文字は、切ったあとも引用符で閉じる。 */
export function truncate(text: string): string {
  const chars = Array.from(text);
  if (chars.length <= maxSummaryLength) {
    return text;
  }
  const head = chars.slice(0, maxSummaryLength - 1).join("");
  return text.startsWith('"') ? `${head}…"` : `${head}…`;
}

/** 開いた値の子の1つと、その行に出す名前。 */
export interface ChildEntry {
  name: string;
  value: Value;
}

/**
 * 開いた値の子の並びと、それぞれの行の名前。
 *
 * - 名前のある子（構造体のフィールドなど）: その名前
 * - ポインタの指す先: `*` と親の名前（例: `*obj`）
 * - map: キーと要素が交互に並ぶ（Delve）ので、要素の行にし、名前をキーの要約にする（例: `"app"`）。
 *   キーが子を持つ（構造体のキーなど）なら、キーと要素の両方の行を `[0] キー`、`[0]` の名前で出す
 * - interface の中の値: かっこに入れた値の型（例: `(*v1.Pod)`）
 * - そのほかの名前のない子（スライスと配列の要素）: `[0]` のような添え字
 */
export function childEntries(parent: Value, parentName: string): ChildEntry[] {
  const type = parent.concreteType || parent.type;
  if (type.startsWith("map[") && parent.concreteType === "") {
    return mapEntries(parent.children);
  }
  return parent.children.map((value, i) => ({ name: value.name || unnamedChildName(parent, parentName, i), value }));
}

function unnamedChildName(parent: Value, parentName: string, index: number): string {
  if (parent.concreteType !== "") {
    return `(${shortTypeName(parent.concreteType)})`;
  }
  return parent.type.startsWith("*") ? `*${parentName}` : `[${index}]`;
}

function mapEntries(children: readonly Value[]): ChildEntry[] {
  const entries: ChildEntry[] = [];
  for (let i = 0; i + 1 < children.length; i += 2) {
    const key = children[i];
    const element = children[i + 1];
    if (!key || !element) {
      continue;
    }
    const index = i / 2;
    if (key.children.length > 0) {
      entries.push({ name: `[${index}] キー`, value: key }, { name: `[${index}]`, value: element });
    } else {
      entries.push({ name: summarizeValue(key), value: element });
    }
  }
  return entries;
}
