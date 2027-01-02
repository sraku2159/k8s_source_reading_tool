import { createPreference } from "../../ui/preference";

/*
 * ソースコードの文字の大きさ。読む画面のエディタと、ほかの画面で開くソースコード（SourcePane）で同じ大きさを使い、ブラウザに
 * 残す。大きさの計算は純粋な関数にする。
 */

/** 選べる文字の大きさ（px）。小さい順。 */
export const fontSizes = [10, 11, 12, 13, 14, 16, 18, 20, 24, 28] as const;

/** 何も選んでいないときの文字の大きさ（px）。 */
export const defaultFontSize = 12;

/** 残した文字列を文字の大きさにする。選べる大きさでなければ、デフォルトの大きさにする。 */
export function parseFontSize(raw: string | null): number {
  return fontSizes.find((size) => String(size) === raw) ?? defaultFontSize;
}

/** size の次に大きい文字の大きさ。いちばん大きいときは undefined。 */
export function largerFontSize(size: number): number | undefined {
  return fontSizes.find((s) => s > size);
}

/** size の次に小さい文字の大きさ。いちばん小さいときは undefined。 */
export function smallerFontSize(size: number): number | undefined {
  return fontSizes.findLast((s) => s < size);
}

/** ソースコードの文字の大きさ。どの画面で変えても、すべての画面のソースコードに使う。 */
export const fontSizePreference = createPreference<number>("kaidoku-dev-source-font-size", {
  parse: parseFontSize,
  format: String,
});
