import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { ProbeDefinitionSchema, type ListedProbe, type ProbeDefinition } from "../../gen/ui/v1/ui_pb";
import { parseFunctionName } from "../detailed/detailed";
import { codeName } from "../submit/submit";

/** 関数のどこを観測するか（domain.ProbePoint と同じ）。 */
export type ProbePoint = "entry" | "return" | "line";

/** 観測する箇所を足すフォームの入力。line は入力欄の文字列のまま持つ。 */
export interface ProbeForm {
  id: string;
  function: string;
  point: ProbePoint;
  file: string;
  line: string;
  condition: string;
  stepKind: string;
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

/** 定義 d を元にしたフォーム（足した定義を直すとき、組み込みの定義をもとに足すとき）。 */
export function formFromDefinition(d: ProbeDefinition): ProbeForm {
  const point = pointOf(d);
  return {
    id: d.id,
    function: d.function,
    point,
    file: point === "line" ? d.file : "",
    line: point === "line" ? d.line.toString() : "",
    condition: d.condition,
    stepKind: d.stepKind,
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

/** 観測する位置の一言（例: 入口、戻り、pkg/a.go の 42 行目）。 */
export function describePoint(d: ProbeDefinition): string {
  switch (pointOf(d)) {
    case "entry":
      return "入口";
    case "return":
      return "戻り";
    case "line":
      return `${d.file} の ${d.line.toString()} 行目`;
  }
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
    labels.push("書いたときと今のビルドの版が違うので使わない");
  }
  return labels;
}

/** 一覧の観測する箇所を見分けるキー（出どころと ID）。外した組み込みと、同じ ID の足した定義が並ぶことがある。 */
export function probeKey(p: ListedProbe): string {
  return `${p.added ? "added" : "builtin"}\n${p.definition?.id ?? ""}`;
}

/** いつ効くかの説明（画面に1回出す）。 */
export const whenEffectiveNote =
  "足す・外す・戻すと、記録の途中ならすぐそのトレースに反映します。プロセスは止めず、起動し直しません。記録していなければ次の記録から効きます。足した定義はバックエンドを終えると消えます。";

/** 行の定義の版の説明。 */
export const linePinNote =
  "行を観測する定義は、今のビルドの版（コミット）で書いたものとして持ち、版が変わると使いません。";

/** 変更は持ったが記録の途中のトレースに反映できなかったときの文。reason が空なら undefined。 */
export function notAppliedNote(reason: string): string | undefined {
  return reason === ""
    ? undefined
    : `変更は持ちましたが、記録の途中のトレースには反映できませんでした。次の記録から効きます（${reason}）`;
}

/** 操作の誤りの種類ごとの説明。 */
const codeDescriptions: Partial<Record<Code, string>> = {
  [Code.FailedPrecondition]:
    "このコンポーネントはまだビルドしていないか、この起動のしかたでは観測する箇所を変えられません",
  [Code.InvalidArgument]: "定義が正しくありません",
  [Code.NotFound]: "見つかりません。すでに戻したのかもしれません",
  [Code.Unavailable]: "バックエンドにつながりません",
};

/** 操作 action（例: 観測する箇所の追加）に失敗したときの文。 */
export function describeProbeError(action: string, err: unknown): string {
  const e = ConnectError.from(err);
  const reason = codeDescriptions[e.code];
  const head = reason ? `${action}に失敗しました。${reason}` : `${action}に失敗しました`;
  return `${head}（${codeName(e.code)}）: ${e.rawMessage}`;
}

/** 観測する箇所のページを、file の line を観測する定義が入った状態で開くリンク先。 */
export function probeLineLink(component: string, file: string, line: number): string {
  return `/components/${encodeURIComponent(component)}/probes?${new URLSearchParams({ file, line: String(line) }).toString()}`;
}
