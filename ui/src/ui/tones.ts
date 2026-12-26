import { useCallback, useState } from "react";
import { defaultTokens, tokensFromGrayTint, type DesignTokens, type GrayTint } from "./tokens";

/*
 * 色調。背景と線の灰色の色合いを選べるようにする。どの色調も、明るさの並び、色の役割の色、角の丸み、フォントは
 * デフォルトと同じにし、灰色の色相と鮮やかさだけを替える（tokens.ts の tokensFromGrayTint）。
 * 選んだ色調はブラウザの localStorage に残し、次に開いたときも使う。読み書きの形は純粋な関数にし、localStorage は
 * 引数で受け取る（テストではフェイクの保存先を渡す）。
 */

/** 色調の名前。 */
export const toneIds = ["blueGray", "gray", "warmGray", "greenGray"] as const;
export type ToneId = (typeof toneIds)[number];

/** 色調1つ。label は画面に出す名前。 */
export type Tone = { id: ToneId; label: string; tokens: DesignTokens };

const toneOf = (id: ToneId, label: string, tint: GrayTint): Tone => ({
  id,
  label,
  tokens: tokensFromGrayTint(tint, { light: `kaidoku-${id}-light`, dark: `kaidoku-${id}-dark` }),
});

/** 選べる色調。先頭がデフォルト。 */
export const tones: readonly Tone[] = [
  { id: "blueGray", label: "青みの灰色", tokens: defaultTokens },
  // 鮮やかさ 0 の灰色。色の気配がいちばん少ない。
  toneOf("gray", "灰色", { hue: 0, darkChroma: 0, lightChroma: 0 }),
  // 黄みに寄せた灰色。紙のように少し暖かく見える。
  toneOf("warmGray", "暖かい灰色", { hue: 75, darkChroma: 0.012, lightChroma: 0.006 }),
  // 緑みに寄せた灰色。青みの灰色より落ち着いて見える。
  toneOf("greenGray", "緑がかった灰色", { hue: 160, darkChroma: 0.012, lightChroma: 0.006 }),
];

/** デフォルトの色調。 */
export const defaultToneId: ToneId = "blueGray";

const isToneId = (v: string | null): v is ToneId => toneIds.some((id) => id === v);

/** id の色調。 */
export function toneById(id: ToneId): Tone {
  return tones.find((t) => t.id === id) ?? tones[0];
}

/** 色調を残す localStorage のキー。 */
export const toneKey = "kaidoku-dev-tone";

/** 読み書きに使う保存先。localStorage か、テストのフェイクの保存先。 */
export type ToneStorage = Pick<Storage, "getItem" | "setItem">;

/** 残した文字列を色調の名前に直す。何も残っていないときや、知らない名前のときはデフォルトにする。 */
export function parseTone(raw: string | null): ToneId {
  return isToneId(raw) ? raw : defaultToneId;
}

/** 保存先から色調を読む。保存先がないときや、読めないとき（ブラウザの設定で localStorage を使えないときなど）はデフォルトにする。 */
export function readTone(storage: ToneStorage | undefined): ToneId {
  try {
    return parseTone(storage?.getItem(toneKey) ?? null);
  } catch {
    return defaultToneId;
  }
}

/** 保存先に色調を書く。書けないときは何もしない（今の画面の色調は変わり、次に開いたときはデフォルトになる）。 */
export function writeTone(storage: ToneStorage | undefined, id: ToneId): void {
  try {
    storage?.setItem(toneKey, id);
  } catch {
    // 残せなくても、今の画面の切り替えはそのまま使える。
  }
}

/** ブラウザの localStorage。ないときや、触るだけでエラーになるときは undefined。 */
function browserStorage(): ToneStorage | undefined {
  try {
    return typeof window === "undefined" ? undefined : window.localStorage;
  } catch {
    return undefined;
  }
}

/** 今の色調と、選び直す関数。最初の描画から残した色調を使うので、開いた直後に色が変わらない。選ぶたびに localStorage に残す。 */
export function useStoredTone(storage: ToneStorage | undefined = browserStorage()): [ToneId, (id: ToneId) => void] {
  const [tone, setTone] = useState(() => readTone(storage));
  const choose = useCallback(
    (id: ToneId) => {
      setTone(id);
      writeTone(storage, id);
    },
    [storage],
  );
  return [tone, choose];
}
