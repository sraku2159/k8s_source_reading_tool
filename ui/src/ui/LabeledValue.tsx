import { Text } from "@mantine/core";
import type { ReactNode } from "react";

/** 「止めた時間 85 ミリ秒」のような、薄い色の項目名と値の1組。項目名と値のあいだに空白を入れる。 */
export function LabeledValue({ label, children }: { label: string; children: ReactNode }) {
  return (
    <Text size="sm">
      <Text span c="dimmed" inherit>
        {label}
      </Text>{" "}
      {children}
    </Text>
  );
}
