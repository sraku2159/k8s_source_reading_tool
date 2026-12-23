import { Box, Text } from "@mantine/core";
import type { ReactNode } from "react";

/** 項目名と値の1組。 */
export interface Fact {
  label: string;
  value: ReactNode;
}

/**
 * 項目名と値の組を2列に並べる。dt と dd を dl の直下に交互に置くので、項目名から隣の値をたどれる
 * （e2e とシナリオは dt の次の dd を読む）。monospace は、値が名前や ID のときに等幅で出す。
 */
export function FactList({ facts, monospace = false }: { facts: Fact[]; monospace?: boolean }) {
  return (
    <Box
      component="dl"
      m={0}
      style={{
        display: "grid",
        gridTemplateColumns: "max-content minmax(0, 1fr)",
        columnGap: "var(--mantine-spacing-md)",
        rowGap: 4,
      }}
    >
      {facts.flatMap(({ label, value }) => [
        <Text key={`${label}-label`} component="dt" size="sm" c="dimmed">
          {label}
        </Text>,
        <Text
          key={`${label}-value`}
          component="dd"
          size="sm"
          m={0}
          ff={monospace ? "monospace" : undefined}
          style={{ overflowWrap: "anywhere" }}
        >
          {value}
        </Text>,
      ])}
    </Box>
  );
}
