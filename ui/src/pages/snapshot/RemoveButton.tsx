import { Button, Group, Paper, Text } from "@mantine/core";
import { useState } from "react";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";

/**
 * 消すボタン。押し間違えで消さないよう、1度押すと confirm の文と確かめるボタンに変わり、もう1度押すと消す。
 * 確かめるあいだは、並んでいる行の幅いっぱいに出す（折り返す Group の中に置くと、次の行に回る）。
 * disabled は、消すものがないこと。loading は、消している途中か。
 */
export function RemoveButton({
  confirm,
  disabled = false,
  loading = false,
  onRemove,
}: {
  confirm: string;
  disabled?: boolean;
  loading?: boolean;
  onRemove: () => void;
}) {
  const [confirming, setConfirming] = useState(false);
  if (!confirming || disabled) {
    return (
      <Button
        leftSection={<Glyph icon={actionIcons.remove} />}
        color="danger"
        variant="light"
        disabled={disabled}
        loading={loading}
        style={{ alignSelf: "flex-start" }}
        onClick={() => setConfirming(true)}
      >
        消す
      </Button>
    );
  }
  return (
    <Paper
      aria-label="削除の確認"
      p="xs"
      radius="sm"
      bg="var(--mantine-color-danger-light)"
      style={{ flexBasis: "100%" }}
    >
      <Group gap="xs">
        <Text component="span" size="sm" style={{ flex: "1 1 20em" }}>
          {confirm}
        </Text>
        <Group gap="xs">
          <Button
            leftSection={<Glyph icon={actionIcons.remove} />}
            color="danger"
            onClick={() => {
              setConfirming(false);
              onRemove();
            }}
          >
            消してよい
          </Button>
          <Button variant="default" onClick={() => setConfirming(false)}>
            やめる
          </Button>
        </Group>
      </Group>
    </Paper>
  );
}
