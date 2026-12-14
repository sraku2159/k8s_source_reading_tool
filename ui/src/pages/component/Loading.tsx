import { Group, Loader, Text } from "@mantine/core";
import type { ReactNode } from "react";

/** 読み込み中の表示と、その文。 */
export function Loading({ children }: { children: ReactNode }) {
  return (
    <Group gap="xs">
      <Loader size="sm" />
      <Text size="sm">{children}</Text>
    </Group>
  );
}
