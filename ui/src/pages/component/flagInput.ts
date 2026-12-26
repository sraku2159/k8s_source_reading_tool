/** 数の入力1つの確かめ方。valid は Go が受け取る書き方か、expected は受け取る書き方の説明。 */
interface NumberInput {
  valid: (text: string) => boolean;
  expected: string;
}

const signedInt: NumberInput = { valid: (text) => goInteger(text, true), expected: "整数を入れてください（例: 5）" };
const unsignedInt: NumberInput = {
  valid: (text) => goInteger(text, false),
  expected: "0 以上の整数を入れてください（例: 5）",
};
const float: NumberInput = { valid: goFloat, expected: "数を入れてください（例: 1.5）" };
const duration: NumberInput = {
  valid: goDuration,
  expected: "単位の付いた時間を入れてください（例: 30s、1m30s、2h）",
};

/** --help に書かれた型ごとの、数の入力の確かめ方。ここにない型（string や、コンポーネントごとの型）は確かめない。 */
const numberInputs: Readonly<Record<string, NumberInput>> = {
  int: signedInt,
  int8: signedInt,
  int16: signedInt,
  int32: signedInt,
  int64: signedInt,
  uint: unsignedInt,
  uint8: unsignedInt,
  uint16: unsignedInt,
  uint32: unsignedInt,
  uint64: unsignedInt,
  // klog の -v。10進の整数だけを受け取る。
  Level: { valid: (text) => /^[+-]?\d+$/.test(text), expected: signedInt.expected },
  float: float,
  float32: float,
  float64: float,
  duration,
};

/**
 * 型 type の設定値の入力 text が、コンポーネントが受け取れない書き方なら、何を入れればよいかを返す。受け取れるか、ここでは決められ
 * なければ undefined。空はデフォルト値に戻す指定なので、確かめない。値の範囲はコンポーネントごとに違うので見ない。
 */
export function flagInputError(type: string, text: string): string | undefined {
  const input = Object.hasOwn(numberInputs, type) ? numberInputs[type] : undefined;
  return input === undefined || text === "" || input.valid(text) ? undefined : input.expected;
}

/** 変えた値 edits のうち、コンポーネントが受け取れない書き方のものの名前を、flags の順に返す。 */
export function invalidFlags(
  flags: readonly { name: string; type: string }[],
  edits: Readonly<Record<string, string>>,
): string[] {
  return flags
    .filter((f) => Object.hasOwn(edits, f.name) && flagInputError(f.type, edits[f.name]) !== undefined)
    .map((f) => f.name);
}

/** Go の整数リテラル（strconv.ParseInt の base 0）。0x、0o、0b と、0 から始まる8進、桁の区切りの _ を含む。 */
function goInteger(text: string, signed: boolean): boolean {
  const digits = signed ? text.replace(/^[+-]/, "") : text;
  return /^(0[xX](_?[0-9a-fA-F])+|0[oO](_?[0-7])+|0[bB](_?[01])+|0(_?[0-7])*|[1-9](_?\d)*)$/.test(digits);
}

/** Go の小数（strconv.ParseFloat）。16進の書き方はまれで、細かい決まりをコピーせず、受け取れるものとして通す。 */
function goFloat(text: string): boolean {
  return /^[+-]?((\d+\.?\d*|\.\d+)(e[+-]?\d+)?|inf|infinity|nan|0x.+)$/i.test(text);
}

/** Go の時間（time.ParseDuration）。0 だけは単位がなくてもよい。 */
function goDuration(text: string): boolean {
  return /^[+-]?(0|((\d+\.?\d*|\.\d+)(ns|us|µs|μs|ms|s|m|h))+)$/.test(text);
}
