import { useCallback, useState } from "react";

/** 詳しい内容のモーダルで開いている項目。name は閉じたあとも残し、閉じる動きのあいだも中身を出せるようにする。 */
export interface Detail {
  name?: string;
  opened: boolean;
  open: (name: string) => void;
  close: () => void;
}

/** 表の項目の詳しい内容を出すモーダルの開け閉め。 */
export function useDetail(): Detail {
  const [state, setState] = useState<{ name?: string; opened: boolean }>({ opened: false });
  const open = useCallback((name: string) => setState({ name, opened: true }), []);
  const close = useCallback(() => setState((s) => ({ ...s, opened: false })), []);
  return { ...state, open, close };
}
