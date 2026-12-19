import { Stack, Title } from "@mantine/core";
import { BreakpointTools } from "./breakpoint/BreakpointTools";

/** ブレークポイントのページ。中身は読む画面の横のパネルの「ブレークポイント」タブと同じ部品（BreakpointTools）。 */
export function BreakpointPage() {
  return (
    <Stack component="section" gap="md">
      <Title order={1} size="h2">
        ブレークポイント
      </Title>
      <BreakpointTools />
    </Stack>
  );
}
