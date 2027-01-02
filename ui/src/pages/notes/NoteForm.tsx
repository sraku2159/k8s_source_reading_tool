import { Button, Group, Stack, Textarea } from "@mantine/core";
import { useState } from "react";
import type { FailureNotice } from "../../api/failure";
import { FailureAlert } from "../../ui/FailureAlert";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";

/**
 * メモの本文を書く入力。onSave が失敗の通知を返したら、入力を残したまま出す。保存できたら onDone を呼ぶ。ほかのフォームの中にも
 * 置けるように、form の要素は使わない。
 */
export function NoteForm({
  label,
  body: initial = "",
  onSave,
  onDone,
}: {
  label: string;
  body?: string;
  onSave: (body: string) => Promise<FailureNotice | undefined>;
  onDone: () => void;
}) {
  const [body, setBody] = useState(initial);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<FailureNotice>();
  const save = () => {
    setSaving(true);
    void onSave(body).then((f) => {
      setSaving(false);
      setFailure(f);
      if (!f) {
        onDone();
      }
    });
  };
  return (
    <Stack gap="xs" role="group" aria-label={label}>
      <Textarea
        label={label}
        description="Markdown で書けます。"
        value={body}
        onChange={(e) => setBody(e.currentTarget.value)}
        autosize
        minRows={3}
        disabled={saving}
        data-autofocus
        autoFocus
      />
      <Group gap="sm">
        <Button
          size="xs"
          leftSection={<Glyph icon={actionIcons.save} size="small" />}
          disabled={body.trim() === ""}
          loading={saving}
          onClick={save}
        >
          メモを保存する
        </Button>
        <Button size="xs" variant="default" disabled={saving} onClick={onDone}>
          書くのをやめる
        </Button>
      </Group>
      <FailureAlert failure={failure} />
    </Stack>
  );
}
