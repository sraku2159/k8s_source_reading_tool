import { Group, Text } from "@mantine/core";
import type { ReactNode } from "react";
import { Glyph } from "./Glyph";
import { emptyIcons, type EmptyKind } from "./icons";

/**
 * 一覧やページに出すものがないときの文。種類に合ったアイコンを文の前に置き、薄い文字で出す。kind は、まだ何もない
 * （none、デフォルト）、絞り込みに当てはまるものがない（no-match）、理由があって出せない（reason）のどれか。
 */
export function EmptyState({ kind = "none", children }: { kind?: EmptyKind; children: ReactNode }) {
  return (
    <Group gap="xs" wrap="nowrap" c="dimmed">
      <span style={{ display: "inline-flex", flexShrink: 0 }}>
        <Glyph icon={emptyIcons[kind]} />
      </span>
      <Text size="sm" c="dimmed">
        {children}
      </Text>
    </Group>
  );
}
