import { useState } from "react";

/*
 * 左のメニューを畳んだかどうかを、ブラウザの localStorage に残す。次に開いたときも、同じ幅でメニューを出す。
 * 値の読み書きの形は純粋な関数にし、localStorage は引数で受け取る（テストではフェイクの保存先を渡す）。
 */

/** 畳んだかどうかを残す localStorage のキー。 */
export const navCollapsedKey = "kaidoku-dev-nav-collapsed";

/** 残した文字列を、畳んでいるかどうかに直す。何も残っていないときや、知らない値のときは広げた形（false）にする。 */
export function parseNavCollapsed(raw: string | null): boolean {
  return raw === "true";
}

/** 畳んでいるかどうかを、残す文字列にする。 */
export function serializeNavCollapsed(collapsed: boolean): string {
  return collapsed ? "true" : "false";
}

/** 読み書きに使う保存先。localStorage か、テストのフェイクの保存先。 */
export type NavCollapseStorage = Pick<Storage, "getItem" | "setItem">;

/**
 * 保存先から、畳んでいるかどうかを読む。保存先がないときや、読めないとき（ブラウザの設定で localStorage を
 * 使えないときなど）は広げた形にする。
 */
export function readNavCollapsed(storage: NavCollapseStorage | undefined): boolean {
  try {
    return parseNavCollapsed(storage?.getItem(navCollapsedKey) ?? null);
  } catch {
    return false;
  }
}

/** 保存先に、畳んでいるかどうかを書く。書けないときは何もしない（今の画面の幅は変わり、次に開いたときは広げた形になる）。 */
export function writeNavCollapsed(storage: NavCollapseStorage | undefined, collapsed: boolean): void {
  try {
    storage?.setItem(navCollapsedKey, serializeNavCollapsed(collapsed));
  } catch {
    // 残せなくても、今の画面の切り替えはそのまま使える。
  }
}

/** ブラウザの localStorage。ないときや、触るだけでエラーになるときは undefined。 */
function browserStorage(): NavCollapseStorage | undefined {
  try {
    return typeof window === "undefined" ? undefined : window.localStorage;
  } catch {
    return undefined;
  }
}

/**
 * 左のメニューを畳んでいるかどうかと、切り替える関数。最初の描画から残した値を使うので、開いた直後に幅が動かない。
 * 切り替えるたびに localStorage に残す。
 */
export function useNavCollapsed(): [collapsed: boolean, toggle: () => void] {
  const [collapsed, setCollapsed] = useState(() => readNavCollapsed(browserStorage()));
  const toggle = () => {
    const next = !collapsed;
    setCollapsed(next);
    writeNavCollapsed(browserStorage(), next);
  };
  return [collapsed, toggle];
}
