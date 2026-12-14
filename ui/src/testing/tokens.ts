import type { MantineColorsTuple } from "@mantine/core";
import { colorRoles, type ColorRole, type DesignTokens } from "../ui/tokens";

/** 10 個の色の並び。shade の色を全部に置く。 */
export const tuple = (shade: string): MantineColorsTuple => [
  shade,
  shade,
  shade,
  shade,
  shade,
  shade,
  shade,
  shade,
  shade,
  shade,
];

/** defaultTokens と値がすべて違う、テストのためのトークン。別のテーマを作れることを確かめる。 */
export const otherTokens: DesignTokens = {
  colors: Object.fromEntries(colorRoles.map((r) => [r, tuple("#123456")])) as Record<ColorRole, MantineColorsTuple>,
  base: { gray: tuple("#eeeeee"), dark: tuple("#222222") },
  radius: { defaultRadius: "lg", scale: { xs: "4px", sm: "6px", md: "10px", lg: "14px", xl: "20px" } },
  font: { body: "sans-serif", monospace: "monospace", headingWeight: "700" },
  motion: { transition: "120ms", glow: "3s", recordingPulse: "2s", flowDot: "2.5s" },
  editor: { light: "my-light", dark: "my-dark" },
};
