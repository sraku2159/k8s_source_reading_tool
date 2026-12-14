import { useMantineTheme } from "@mantine/core";
import type { DesignTokens } from "./tokens";

/** 今のテーマのトークン。CSS 変数にできない値（Monaco のテーマ、SVG の動きの時間）を部品が読むときに使う。 */
export function useDesignTokens(): DesignTokens {
  return useMantineTheme().other.tokens;
}
