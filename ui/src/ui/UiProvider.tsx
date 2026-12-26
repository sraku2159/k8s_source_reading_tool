import "@mantine/core/styles.layer.css";
import "./motion.css";
import "./surfaces.css";
import { MantineProvider } from "@mantine/core";
import { useMemo, type ReactNode } from "react";
import { cssVariablesResolver, themeFromTokens } from "./theme";
import { ToneContext } from "./ToneContext";
import { toneById, useStoredTone, type ToneStorage } from "./tones";

/**
 * 部品ライブラリ（Mantine）の部品を使えるようにする外枠。本物の入口、ブラウザのテストの入口、vitest の描画で同じものを
 * 使う。CSS は @layer mantine に入れたバージョンを読むので、レイヤーのない React Flow と Monaco の CSS が上に来る。
 * 色、角の丸み、フォント、動きの時間はトークン（tokens.ts）から作ったテーマと CSS 変数で決める。背景の明るさと線を
 * 部品に当てる CSS は surfaces.css にまとめる。
 * 画面の色は、デフォルトで暗い色にする（docs/decisions/0028-ui-design-rules.md）。ヘッダーの切り替えで選んだもの
 * （明るい、暗い、OS に合わせる）はブラウザに残り、次に開いたときはそちらを使う。画面の動き（ノードの光、流れる点、
 * ページの切り替え）は motion.css にまとめる。
 * 背景と線の灰色の色調（tones.ts）も、ヘッダーで選んだものをブラウザに残し、そのトークンでテーマを作る。
 * toneStorage はテストでフェイクの保存先を渡すためのもので、本物の入口では渡さない（ブラウザの localStorage を使う）。
 */
export function UiProvider({ children, toneStorage }: { children: ReactNode; toneStorage?: ToneStorage }) {
  const [tone, choose] = useStoredTone(toneStorage);
  const theme = useMemo(() => themeFromTokens(toneById(tone).tokens), [tone]);
  const choice = useMemo(() => ({ tone, choose }), [tone, choose]);
  return (
    <ToneContext value={choice}>
      <MantineProvider theme={theme} cssVariablesResolver={cssVariablesResolver} defaultColorScheme="dark">
        {children}
      </MantineProvider>
    </ToneContext>
  );
}
