import { Group, Stack, Text, ThemeIcon } from "@mantine/core";
import { Glyph } from "../../ui/Glyph";
import { badgeIcons } from "../../ui/icons";

/** 順番に進めることの1つ。state は、済んだ（done）、いましている（now）、まだ（later）。ないときは、進み具合を出さない。 */
export interface GuideStep {
  title: string;
  detail?: string;
  state?: "done" | "now" | "later";
}

/** 番号を付けた手順。済んだものにはチェックを、いましているものには色を付ける。 */
export function StepGuide({ label, steps }: { label: string; steps: readonly GuideStep[] }) {
  return (
    <Stack component="ol" aria-label={label} gap="xs" m={0} p={0} style={{ listStyle: "none" }}>
      {steps.map((s, i) => (
        <Group
          component="li"
          key={s.title}
          gap="sm"
          wrap="nowrap"
          align="flex-start"
          aria-current={s.state === "now" ? "step" : undefined}
        >
          <ThemeIcon
            variant={s.state === "now" ? "filled" : s.state === "done" ? "light" : "default"}
            size={24}
            radius="xl"
            aria-hidden={s.state === "done" ? undefined : true}
            aria-label={s.state === "done" ? "済み" : undefined}
            role={s.state === "done" ? "img" : undefined}
          >
            {s.state === "done" ? (
              <Glyph icon={badgeIcons.done} size="small" />
            ) : (
              <Text span size="xs" fw={700}>
                {i + 1}
              </Text>
            )}
          </ThemeIcon>
          <Stack gap={0} style={{ minWidth: 0 }}>
            <Text
              size="sm"
              fw={s.state === undefined || s.state === "now" ? 600 : undefined}
              c={s.state === "later" ? "dimmed" : undefined}
            >
              {s.title}
            </Text>
            {s.detail ? (
              <Text size="sm" c="dimmed">
                {s.detail}
              </Text>
            ) : null}
          </Stack>
        </Group>
      ))}
    </Stack>
  );
}
