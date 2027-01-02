import { useFocusTrap, useMergedRef } from "@mantine/hooks";
import { createContext, useContext, useRef, useState, type KeyboardEvent, type RefCallback } from "react";

/*
 * ペインを画面いっぱいに広げ、元の大きさに戻す。モーダルに移さず、同じ要素の位置と大きさだけを CSS（surfaces.css の
 * data-kd-expanded）で変えるので、中の部品は作り直されず、書き換え中の中身、スクロールの位置、開いたものが残る。
 * 広げているのは一時的な状態なので、ブラウザには残さない。
 */

/** ペインを広げているかどうかと、切り替える関数。 */
export interface PaneExpansion {
  expanded: boolean;
  toggle: () => void;
  /** 元の大きさに戻す。広げていなければ何もしない。 */
  collapse: () => void;
}

const ExpansionContext = createContext<PaneExpansion | undefined>(undefined);

/** ペインの中の部品（広げるボタンなど）に、広げているかどうかを渡す。 */
export const PaneExpansionProvider = ExpansionContext;

/** 囲んでいるペインを広げているかどうか。広げられるペインの外では undefined。 */
export function usePaneExpansion(): PaneExpansion | undefined {
  return useContext(ExpansionContext);
}

/** 広げられるペイン。props をペインの要素に付け、中身を PaneExpansionProvider で囲む。 */
export interface ExpandablePane {
  expansion: PaneExpansion;
  props: {
    ref: RefCallback<HTMLElement>;
    "data-kd-expanded": true | undefined;
    onKeyDown: (event: KeyboardEvent) => void;
  };
  /**
   * 広げる前のペインの高さ（px）。広げているあいだだけある。広げたペインは元の場所からなくなるので、まわりの高さが縮んで
   * スクロールの位置がずれないよう、ペインを囲む要素をこの高さにする。
   */
  heldHeight: number | undefined;
}

/**
 * ペインを広げられるようにする。available が false のあいだは広げない（中に元の大きさに戻すボタンがないときなど）。
 * 広げている途中で false になったら元の大きさに戻し、true に戻ってもそのままにする。
 * 広げているあいだは、後ろに隠れた部品にキーボードで移らないようにし、Esc で元の大きさに戻す。
 */
export function useExpandablePane(available = true): ExpandablePane {
  const [held, setHeld] = useState<number>();
  // 広げられなくなったら、広げた状態も消す。残すと、また広げられるようになったときに、何も押さなくても広がってしまう。
  if (!available && held !== undefined) {
    setHeld(undefined);
  }
  const expanded = available && held !== undefined;
  const node = useRef<HTMLElement>(null);
  const ref = useMergedRef(node, useFocusTrap(expanded));
  const collapse = () => setHeld(undefined);
  const toggle = () => setHeld(expanded ? undefined : (node.current?.offsetHeight ?? 0));
  // エディタの検索を閉じる Esc のように、中の部品が先に使った Esc と、日本語の変換を取り消す Esc では戻さない。
  const onKeyDown = (event: KeyboardEvent) => {
    if (expanded && event.key === "Escape" && !event.defaultPrevented && !event.nativeEvent.isComposing) {
      event.preventDefault();
      collapse();
    }
  };
  return {
    expansion: { expanded, toggle, collapse },
    props: { ref, "data-kd-expanded": expanded || undefined, onKeyDown },
    heldHeight: expanded ? held : undefined,
  };
}
