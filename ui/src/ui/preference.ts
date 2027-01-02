import { useSyncExternalStore } from "react";

/*
 * ブラウザの localStorage に残す、表示の設定1つ分の読み書き。同じ設定を使う部品が画面に2つ以上あっても、1つで変えれば
 * ほかも同じ値になる。文字列との変換は純粋な関数で渡し、localStorage は引数で受け取る（テストではフェイクを渡す）。
 */

/** 読み書きに使う保存先（localStorage の一部）。 */
export type PreferenceStorage = Pick<Storage, "getItem" | "setItem">;

/** 設定の値と、残す文字列との変換。parse は、残した文字列がないとき（null）と読めない文字列のとき、デフォルトの値を返す。 */
export interface PreferenceCodec<T> {
  parse: (raw: string | null) => T;
  format: (value: T) => string;
}

/** 表示の設定1つ分。subscribe は、値が変わるたびに呼ぶ関数を足し、外す関数を返す。 */
export interface Preference<T> {
  get: () => T;
  set: (value: T) => void;
  subscribe: (listener: () => void) => () => void;
}

/**
 * key に残す設定を作る。保存先がないときや、読み書きでエラーになるとき（ブラウザの設定や容量の上限）は、選んだ値を
 * ページを閉じるまで覚える。
 */
export function createPreference<T extends string | number | boolean>(
  key: string,
  { parse, format }: PreferenceCodec<T>,
  storage: () => PreferenceStorage | undefined = browserStorage,
): Preference<T> {
  const listeners = new Set<() => void>();
  // 保存先に残せなかった値。残せたら消す。
  let unsaved: { value: T } | undefined;
  const save = (value: T): boolean => {
    try {
      const target = storage();
      target?.setItem(key, format(value));
      return target !== undefined;
    } catch {
      return false;
    }
  };
  const load = (): T => {
    try {
      return parse(storage()?.getItem(key) ?? null);
    } catch {
      return parse(null);
    }
  };
  return {
    get: () => (unsaved ? unsaved.value : load()),
    set: (value) => {
      unsaved = save(value) ? undefined : { value };
      listeners.forEach((listener) => listener());
    },
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}

/** 設定の今の値と、変える関数。 */
export function usePreference<T>(preference: Preference<T>): [T, (value: T) => void] {
  return [useSyncExternalStore(preference.subscribe, preference.get), preference.set];
}

/** ブラウザの localStorage。ないときや、触るだけでエラーになるときは undefined。 */
function browserStorage(): PreferenceStorage | undefined {
  try {
    return typeof window === "undefined" ? undefined : window.localStorage;
  } catch {
    return undefined;
  }
}
