import { CaptureSizeSource, type CaptureSpaceComponent, type CaptureSpaceFunction } from "../../gen/ui/v1/ui_pb";
import { formatBytes } from "../../api/bytes";

/**
 * 次の記録で要るスナップショットの量の見積もり（docs/decisions/0033-capture-space.md）の式。画面の説明に出す。
 * バックエンドの usecase.EstimateCaptureSpace と同じ式で、変えるときは両方を変える。
 */
export const captureSpaceFormula = [
  "多くてもこれ以下（上限 U）= Σ M̂(c) × N × P(c)",
  "たぶんこのくらい（期待値 E）= Σ M̄(c) × E[K]",
];

/** 式の値の意味。画面の説明に、式と一緒に出す。 */
export const captureSpaceTerms: { term: string; meaning: string }[] = [
  {
    term: "M̂(c)・M̄(c)",
    meaning:
      "コンポーネント c で取った、残っているスナップショットのうち新しい20個の大きさ（ディスクの使用量）の最大と平均。c のものがなければ、ほかのコンポーネントの新しい20個を代わりに使います。",
  },
  { term: "N", meaning: "関数に指定した、スナップショットを取る回数。" },
  { term: "P(c)", meaning: "次の記録で追跡する c のプロセスの数。取る回数はプロセスごとに数えます。" },
  {
    term: "E[K]",
    meaning:
      "これまでの記録で、関数の入口に当たった回数の平均（取らなかった回も数え、N × P(c) を超えた分は数えません）。同じゴールの記録があれば、それだけで数えます。",
  },
];

/** 「使っている量」に入るものの説明。表の下に出す。 */
export const captureSpaceUsedNote =
  "使っている量には、スナップショットを開くために残したバイナリ（ビルドごとに1つ）も入ります。バイナリの分の空きは、同じビルドの最後のスナップショットを消したときに戻ります。";

/** 見積もりが外れやすい場面。画面の説明に出す。 */
export const captureSpaceCaveats = [
  "記録の途中にプロセスのメモリが増えると、上限 U より大きくなることがあります。",
  "初めてのコンポーネントでは、ほかのコンポーネントの大きさを代わりに使うので、外れることがあります。",
  "まだスナップショットを取っていないビルドで記録すると、一緒に残すバイナリの分（1つ 40〜160 MB ほど）だけ、見積もりより多く使います。",
  "これまでの記録がない関数は、期待値 E を出せません。コンポーネントの E はその関数を除いた和なので、その分だけ少なく出ます。",
];

/** 大きさをどこから出したかの説明。 */
export function describeSizeSource(f: CaptureSpaceFunction): string {
  switch (f.sizeSource) {
    case CaptureSizeSource.COMPONENT:
      return `${f.component} の新しい ${f.sizeSamples} 個から`;
    case CaptureSizeSource.OTHER_COMPONENTS:
      return `${f.component} のものがないので、ほかのコンポーネントの新しい ${f.sizeSamples} 個から`;
    default:
      return "残っているスナップショットがないので見積もれません";
  }
}

/** 関数1つの上限 U の式に値を入れた文。大きさが分からなければ空。 */
export function upperTerms(f: CaptureSpaceFunction): string {
  if (f.sizeSource === CaptureSizeSource.UNSPECIFIED) {
    return "";
  }
  return `${formatBytes(f.sizeMax)} × ${f.limit} 回 × ${f.processes} プロセス = ${formatBytes(f.upper)}`;
}

/** 関数1つの期待値 E の式に値を入れた文。出せなければ、出せない理由。 */
export function expectedTerms(f: CaptureSpaceFunction): string {
  if (!f.hasExpected) {
    return f.sizeSource === CaptureSizeSource.UNSPECIFIED ? "見積もれません" : "これまでの記録がないので出せません";
  }
  const from = f.sameGoal ? `このゴールの記録 ${f.samples} 件` : `これまでの記録 ${f.samples} 件`;
  return `${formatBytes(f.sizeMean)} × ${f.expectedHits.toFixed(1)} 回（${from}の平均）= ${formatBytes(f.expected)}`;
}

/**
 * 関数1つの見積もりの説明（大きさの出どころ、U と E の式に値を入れた文）。関数の名前の後ろに続ける。
 * JSX で文と式を行に分けて書くと空白が抜けたり入ったりするので、文字列で組み立てる。
 */
export function describeFunctionEstimate(f: CaptureSpaceFunction): string {
  if (f.sizeSource === CaptureSizeSource.UNSPECIFIED) {
    return "残っているスナップショットがないので大きさを見積もれず、U にも E にも入れません。";
  }
  const expected = f.hasExpected ? `E は ${expectedTerms(f)}。` : "E はこれまでの記録がないので出せません。";
  return `大きさは ${describeSizeSource(f)}出します。U は ${upperTerms(f)}。${expected}`;
}

/**
 * 表に出す、コンポーネント c の期待値 E と、E に入れなかった関数の数。E を出せた関数が1つもなければ undefined。
 * E を出せない関数（これまでの記録がない、大きさが分からない）があれば、E はその関数を除いた和になる。
 */
export function componentExpected(
  c: CaptureSpaceComponent,
  functions: CaptureSpaceFunction[],
): { expected: bigint; excluded: number } | undefined {
  if (!c.hasExpected) {
    return undefined;
  }
  const excluded = functions.filter((f) => f.component === c.component && !f.hasExpected).length;
  return { expected: c.expected, excluded };
}

/** 空きが U に足りないコンポーネント。 */
export function shortComponents(components: CaptureSpaceComponent[]): CaptureSpaceComponent[] {
  return components.filter((c) => c.short);
}
