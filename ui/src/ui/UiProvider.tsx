import "@mantine/core/styles.layer.css";
import "./motion.css";
import { MantineProvider } from "@mantine/core";
import type { ReactNode } from "react";
import { cssVariablesResolver, theme } from "./theme";

/**
 * 部品ライブラリ（Mantine）の部品を使えるようにする外枠。本物の入口、ブラウザのテストの入口、vitest の描画で同じものを
 * 使う。CSS は @layer mantine に入れた版を読むので、レイヤーのない React Flow と Monaco の CSS が上に来る。
 * 色、角の丸み、フォント、動きの時間はトークン（tokens.ts）から作ったテーマと CSS 変数で決める。
 * 画面の色は、デフォルトで OS の設定（明るい・暗い）に合わせ、ヘッダーの切り替えで選んだものはブラウザに残す
 * （docs/decisions/0021-ui-component-library.md）。画面の動き（ノードの光、流れる点、ページの切り替え）は motion.css に
 * まとめる。
 */
export function UiProvider({ children }: { children: ReactNode }) {
  return (
    <MantineProvider theme={theme} cssVariablesResolver={cssVariablesResolver} defaultColorScheme="auto">
      {children}
    </MantineProvider>
  );
}
