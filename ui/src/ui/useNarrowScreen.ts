import { em, getBreakpointValue, useMantineTheme } from "@mantine/core";
import { useMediaQuery } from "@mantine/hooks";

/** 画面が sm の幅（スマートフォンの縦向きなど）より狭いか。AppShell がナビを上に重ねて出す幅と同じ。 */
export function useNarrowScreen(): boolean {
  const { breakpoints } = useMantineTheme();
  return useMediaQuery(`(max-width: ${em(getBreakpointValue("sm", breakpoints) - 0.1)})`, false, {
    getInitialValueInEffect: false,
  });
}
