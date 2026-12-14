import "@mantine/core/styles.layer.css";
import { MantineProvider } from "@mantine/core";
import type { ReactNode } from "react";
import { theme } from "./theme";

/**
 * 部品ライブラリ（Mantine）の部品を使えるようにする外枠。本物の入口、ブラウザのテストの入口、vitest の描画で同じものを
 * 使う。CSS は @layer mantine に入れた版を読むので、レイヤーのない React Flow と Monaco の CSS が上に来る。
 * 色は、すべての画面を CSS 変数に移すまで明るい色だけにする（docs/decisions/0021-ui-component-library.md）。
 */
export function UiProvider({ children }: { children: ReactNode }) {
  return (
    <MantineProvider theme={theme} forceColorScheme="light">
      {children}
    </MantineProvider>
  );
}
