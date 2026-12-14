import { createTheme } from "@mantine/core";

/**
 * 画面の見た目のテーマ（docs/decisions/0021-ui-component-library.md）。日本語は OS の日本語のフォントで、コードは
 * 等幅のフォントで出す。開発ツールの密な画面なので、部品の大きさはやや小さめにそろえる。動きを減らす設定
 * （prefers-reduced-motion）のときは、Mantine の部品の動きを止める（自前の動きは motion.css で止める）。
 */
export const theme = createTheme({
  fontFamily:
    'system-ui, -apple-system, "Hiragino Sans", "Hiragino Kaku Gothic ProN", "Noto Sans JP", "Yu Gothic UI", sans-serif',
  fontFamilyMonospace: 'ui-monospace, "SF Mono", Menlo, Consolas, "Liberation Mono", monospace',
  primaryColor: "blue",
  defaultRadius: "sm",
  respectReducedMotion: true,
  headings: { fontWeight: "650" },
  components: {
    Button: { defaultProps: { size: "xs" } },
    ActionIcon: { defaultProps: { variant: "subtle" } },
    Table: { defaultProps: { verticalSpacing: 4, horizontalSpacing: "sm" } },
  },
});
