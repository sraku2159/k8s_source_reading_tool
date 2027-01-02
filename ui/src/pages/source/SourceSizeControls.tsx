import { ActionIcon, Button, Group, Text } from "@mantine/core";
import { usePaneExpansion } from "../../ui/expandedPane";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { usePreference } from "../../ui/preference";
import { fontSizePreference, largerFontSize, smallerFontSize } from "./fontSize";

/**
 * ソースコードの大きさを変える操作。文字の大きさと、ペインを画面いっぱいに広げるボタンを並べる。文字の大きさは、すべての
 * 画面のソースコードで同じになり、ブラウザに残る。広げられるペインの外では、広げるボタンを出さない。
 */
export function SourceSizeControls() {
  const [size, setSize] = usePreference(fontSizePreference);
  const expansion = usePaneExpansion();
  const step = (label: string, icon: (typeof actionIcons)["larger"], next: number | undefined) => (
    <ActionIcon
      size="sm"
      variant="default"
      aria-label={label}
      title={label}
      disabled={next === undefined}
      onClick={() => next !== undefined && setSize(next)}
    >
      <Glyph icon={icon} size="small" />
    </ActionIcon>
  );
  return (
    <Group gap="xs">
      <Group gap={4} wrap="nowrap" role="group" aria-label="ソースコードの文字の大きさ">
        <Text size="xs" c="dimmed">
          文字の大きさ
        </Text>
        {step("文字を小さくする", actionIcons.smaller, smallerFontSize(size))}
        <Text size="xs" aria-live="polite">
          {size}px
        </Text>
        {step("文字を大きくする", actionIcons.larger, largerFontSize(size))}
      </Group>
      {expansion ? (
        <Button
          size="compact-xs"
          variant="subtle"
          color="neutral"
          data-autofocus
          leftSection={
            <Glyph icon={expansion.expanded ? actionIcons.leaveFull : actionIcons.fillScreen} size="small" />
          }
          onClick={expansion.toggle}
        >
          {expansion.expanded ? "元の大きさに戻す（Esc）" : "画面いっぱいに広げる"}
        </Button>
      ) : null}
    </Group>
  );
}
