import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code } from "@connectrpc/connect";
import { ProbeDefinitionSchema, UnplacedReason, type ListedProbe, type ProbeDefinition } from "../../gen/ui/v1/ui_pb";
import { parseFunctionName } from "../detailed/detailed";
import { failureNotice, type FailureNotice, type FailureReasons } from "../../api/failure";

/** 関数のどこを観測するか（domain.ProbePoint と同じ）。 */
export type ProbePoint = "entry" | "return" | "line";

/** 観測する箇所を足すフォームの入力。line は入力フィールドの文字列のまま持つ。 */
export interface ProbeForm {
  id: string;
  function: string;
  point: ProbePoint;
  file: string;
  line: string;
  condition: string;
  stepKind: string;
  /** description は、このステップで何が起きるかの説明（2〜3文）。サブゴールの下書きの説明に使う。 */
  description: string;
  extract: ExtractRow[];
}

/** 取り出す値の1行。 */
export interface ExtractRow {
  name: string;
  expr: string;
}

/** 空のフォーム。取り出す値の行は1つ空けておく。 */
export function emptyProbeForm(): ProbeForm {
  return {
    id: "",
    function: "",
    point: "entry",
    file: "",
    line: "",
    condition: "",
    stepKind: "",
    description: "",
    extract: [{ name: "", expr: "" }],
  };
}

/** 定義の観測する位置。 */
export function pointOf(d: Pick<ProbeDefinition, "file" | "line" | "return">): ProbePoint {
  if (d.file !== "" || d.line !== 0n) {
    return "line";
  }
  return d.return ? "return" : "entry";
}

/** 定義 d を元にしたフォーム（足した定義を直すとき、組み込みの定義をコピーして足すとき）。 */
export function formFromDefinition(d: ProbeDefinition): ProbeForm {
  const point = pointOf(d);
  return {
    id: d.id,
    function: d.function,
    point,
    file: point === "line" ? d.file : "",
    // 置けなかった行の定義は行が 0 なので、行は空けて入れてもらう。
    line: point === "line" && d.line !== 0n ? d.line.toString() : "",
    condition: d.condition,
    stepKind: d.stepKind,
    description: d.description,
    extract: d.extract.length > 0 ? d.extract.map((e) => ({ name: e.name, expr: e.expr })) : [{ name: "", expr: "" }],
  };
}

export type ParsedProbe =
  { ok: true; definition: MessageInitShape<typeof ProbeDefinitionSchema> } | { ok: false; message: string };

/**
 * フォームの入力を確かめて、component の定義にする。前後の空白は除き、両方とも空の取り出す値の行は無視する。
 * ここで確かめるのは書き漏れと形だけで、式の文法やシンボルの細かな決まりはバックエンドが確かめる。
 */
export function parseProbeForm(component: string, form: ProbeForm): ParsedProbe {
  const id = form.id.trim();
  if (id === "") {
    return { ok: false, message: "ID を入れてください" };
  }
  if (/\s/.test(id)) {
    return { ok: false, message: "ID に空白は入りません" };
  }
  const fn = parseFunctionName(form.function);
  if (!fn.ok) {
    return fn;
  }
  const stepKind = form.stepKind.trim();
  if (stepKind === "") {
    return { ok: false, message: "ステップの種類を入れてください（例: controller-sync）" };
  }
  const position = parsePosition(form);
  if (!position.ok) {
    return position;
  }
  const rows = form.extract
    .map((r) => ({ name: r.name.trim(), expr: r.expr.trim() }))
    .filter((r) => r.name !== "" || r.expr !== "");
  const half = rows.find((r) => r.name === "" || r.expr === "");
  if (half) {
    return { ok: false, message: "取り出す値は、名前と式の両方を入れてください" };
  }
  return {
    ok: true,
    definition: {
      id,
      component,
      function: fn.function,
      ...position.value,
      condition: form.condition.trim(),
      extract: rows,
      stepKind,
      description: form.description.trim(),
    },
  };
}

type ParsedPosition =
  { ok: true; value: { file: string; line: bigint; return: boolean } } | { ok: false; message: string };

function parsePosition(form: ProbeForm): ParsedPosition {
  switch (form.point) {
    case "entry":
      return { ok: true, value: { file: "", line: 0n, return: false } };
    case "return":
      return { ok: true, value: { file: "", line: 0n, return: true } };
    case "line": {
      const file = form.file.trim();
      if (file === "") {
        return { ok: false, message: "行を観測するときは、ファイルを入れてください" };
      }
      if (file.startsWith("/") || file.split("/").includes("..")) {
        return {
          ok: false,
          message: "ファイルは、リポジトリからの相対パスで入れてください（例: pkg/controller/deployment/sync.go）",
        };
      }
      const line = form.line.trim();
      if (!/^[1-9]\d*$/.test(line)) {
        return { ok: false, message: "行は 1 以上の整数で入れてください" };
      }
      return { ok: true, value: { file, line: BigInt(line), return: false } };
    }
  }
}

/**
 * 観測する位置の一言（例: 入口、戻り、pkg/a.go の 42 行目）。unplaced は、組み込みの定義を今のビルドのソースに置けなかった
 * こと。行の定義の行は 0 になる。
 */
export function describePoint(d: ProbeDefinition, unplaced = false): string {
  switch (pointOf(d)) {
    case "entry":
      return "入口";
    case "return":
      return "戻り";
    case "line":
      if (d.line !== 0n) {
        return `${d.file} の ${d.line.toString()} 行目`;
      }
      return unplaced
        ? `${d.file} の行（今のビルドのソースで行が決まらない）`
        : `${d.file} の、書き換えたバージョンにはない行`;
  }
}

/**
 * 関数の名前のあとに続ける、観測する位置の文（例: 「 の入口」、「、pkg/a.go の 42 行目」）。行の位置は「の」を含むので、「の」では
 * つながない。
 */
export function pointAfterFunction(d: ProbeDefinition, unplaced = false): string {
  const point = describePoint(d, unplaced);
  return pointOf(d) === "line" ? `、${point}` : ` の${point}`;
}

/** 定義を、今のビルドのソースに置けなかったか。 */
export function isUnplaced(p: ListedProbe): boolean {
  return p.unplaced !== UnplacedReason.UNSPECIFIED;
}

/**
 * 置けなかった定義の、理由と、どうなるか、どう直せるかの説明（#786）。置けた定義には undefined を返す。足した定義は、ソースでは
 * 分からないことがあるので記録には使い、記録を始めるときか、記録の途中に足したときに、トレーサーがバイナリで確かめる。記録の途中かを
 * ここでは調べないので、どちらのときに読んでも正しい文にする。
 */
export function unplacedNote(p: ListedProbe): string | undefined {
  if (!isUnplaced(p)) {
    return undefined;
  }
  if (p.added) {
    return `${unplacedReasonText(p)}名前や位置の書き間違いなら、「直す」で直せます。記録では、ビルドしたバイナリでもう一度確かめ、観測できなければこの定義だけを外します。`;
  }
  const effect =
    "この定義は記録に使わないので、この観測を使う関連付けは弱くなります。「直す」からこのバージョンに合う定義を同じ ID で足すと、組み込みの定義の代わりにその定義を使います。";
  return `${unplacedReasonText(p)}${effect}`;
}

function unplacedReasonText(p: ListedProbe): string {
  return unplacedReasonSentence(p.unplaced, p.definition?.file ?? "", p.unplacedLines, p.unplacedVariables);
}

/**
 * 置けなかった理由の文。file は行の定義のファイル、lines は 2か所以上で見つかったときの候補の行、variables は見えない
 * 変数の名前。知らない理由は、ソースを読めなかったこととして書く。
 */
export function unplacedReasonSentence(
  reason: UnplacedReason,
  file: string,
  lines: readonly bigint[],
  variables: readonly string[],
): string {
  switch (reason) {
    case UnplacedReason.FILE_MISSING:
      return `今のビルドのソースに ${file} がありません。`;
    case UnplacedReason.FUNCTION_MISSING:
      return "今のビルドのソースに、この関数がありません。消えたか、名前が変わったか、書き直されています。";
    case UnplacedReason.LINE_NOT_FOUND:
      return "関数はありますが、観測する行のコードが関数の中に見つかりません。";
    case UnplacedReason.LINE_AMBIGUOUS:
      return `観測する行のコードが関数の中に複数あり（${lines.map((n) => `${n.toString()} 行目`).join("、")}）、どれか決められません。`;
    case UnplacedReason.VARIABLE_MISSING:
      if (variables.length > 0 && variables.every((v) => v.startsWith("runtime.curg."))) {
        return `条件の式が読む ${variables.join("、")} が、ビルドに使った Go にありません。`;
      }
      return `条件か取り出す値の式が読む ${variables.join("、")} が、この位置にありません。引数やローカル変数の名前が変わったか、なくなっています。`;
    case UnplacedReason.UNCOMMITTED_CHANGES:
      return "作業ツリーにコミットしていない変更があり、ビルドした行とずれるかもしれないので、行を探していません。";
    default:
      return "ソースを読めなかったので、確かめられませんでした。";
  }
}

/** 保存したトレースの置けなかった理由の名前（domain.UnplacedReason の値、trace.proto の UnplacedProbe.reason）。 */
const unplacedReasonNames: Record<string, UnplacedReason> = {
  "file-missing": UnplacedReason.FILE_MISSING,
  "function-missing": UnplacedReason.FUNCTION_MISSING,
  "line-not-found": UnplacedReason.LINE_NOT_FOUND,
  "line-ambiguous": UnplacedReason.LINE_AMBIGUOUS,
  "variable-missing": UnplacedReason.VARIABLE_MISSING,
  "uncommitted-changes": UnplacedReason.UNCOMMITTED_CHANGES,
  "source-unreadable": UnplacedReason.SOURCE_UNREADABLE,
};

/** 保存したトレースの理由の名前を、理由の値にする。知らない名前は、置けなかったことを隠さないよう SOURCE_UNREADABLE にする。 */
export function unplacedReasonFromName(name: string): UnplacedReason {
  return unplacedReasonNames[name] ?? UnplacedReason.SOURCE_UNREADABLE;
}

/** 一覧の1つの観測する箇所の状態の言葉。出どころが先、ほかの状態が後。 */
export function probeLabels(p: ListedProbe): string[] {
  const labels = [p.added ? "足したもの" : "組み込み"];
  if (p.removed) {
    labels.push("外している");
  }
  if (p.replaces) {
    labels.push("同じ ID の組み込みの代わり");
  }
  if (p.inactive) {
    labels.push("定義を書いたときのコミットと今のビルドのコミットが違うので使わない");
  }
  if (p.notInEdit) {
    labels.push("今のビルドに重ねたバージョンでこの行を書き換えたか消したので使わない");
  }
  if (isUnplaced(p)) {
    labels.push(p.added ? "今のビルドのソースに見つからない" : "今のビルドのソースに置けないので使わない");
  }
  return labels;
}

/** p を外したあとに出す文。組み込みの代わりに足した定義なら、同じ ID の組み込みの定義が一覧に戻ることも書く。 */
export function removedMessage(p: ListedProbe): string {
  const id = p.definition?.id ?? "";
  return p.replaces
    ? `足した ${id} を外しました。同じ ID の組み込みの定義が、一覧に戻りました。`
    : `${id} を外しました。`;
}

/**
 * 一覧の定義をフォームに入れて直せるか。書き換えのバージョンにない行の定義（not_in_edit）は行が 0 なので、フォームに入れても
 * 送れない。直すには、バージョンのソースで行を選んで足し直す。
 */
export function canEditProbe(p: ListedProbe): boolean {
  return !p.notInEdit;
}

/** 直せない定義の「直す」「コピーして足す」に出す理由。直せるなら undefined。 */
export function editBlockedReason(p: ListedProbe): string | undefined {
  return canEditProbe(p)
    ? undefined
    : "このバージョンにない行の定義なので直せません。バージョンのソースで行を選んで足し直してください";
}

/** 一覧の観測する箇所を見分けるキー（出どころと ID）。外した組み込みと、同じ ID の足した定義が並ぶことがある。 */
export function probeKey(p: ListedProbe): string {
  return `${p.added ? "added" : "builtin"}\n${p.definition?.id ?? ""}`;
}

/** いつ効くかの説明（画面に1回出す）。 */
export const whenEffectiveNote =
  "足す・外す・戻すと、記録の途中ならすぐそのトレースに反映します。プロセスは止めず、起動し直しません。記録していなければ次の記録から反映されます。記録の途中にビルドし直したコンポーネントにも、次の記録から反映されます。読んでいるゴールがあるあいだは、足す・外す・戻すとそのゴールに保存します。ないときの変更はどのゴールにも保存せず、バックエンドを終えると消えます。";

/** 行の定義とビルドのコミットの説明。 */
export const linePinNote =
  "行を観測する定義は、今のビルドのコミットと結びつけて持ちます。ビルドのコミットが変わると、その定義は使いません。";

/** 操作のエラーの種類ごとの説明。 */
const codeDescriptions: FailureReasons = {
  [Code.FailedPrecondition]:
    "このコンポーネントはまだビルドしていないか、この起動のしかたでは観測する箇所を変えられません",
  [Code.InvalidArgument]: "定義が正しくありません",
  [Code.NotFound]: "見つかりません。一覧にない ID か、すでに外したか戻したものです",
};

/** 操作 action（例: 観測する箇所の追加）に失敗したときの文。 */
export function describeProbeError(action: string, err: unknown): FailureNotice {
  return failureNotice(action, err, codeDescriptions);
}

/** component の観測する箇所のページのリンク先。 */
export function componentProbesLink(component: string): string {
  return `/components/${encodeURIComponent(component)}/probes`;
}

/** 観測する箇所のページを、file の line を観測する定義が入った状態で開くリンク先。 */
export function probeLineLink(component: string, file: string, line: number): string {
  return `${componentProbesLink(component)}?${new URLSearchParams({ file, line: String(line) }).toString()}`;
}
