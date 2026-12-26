import { Alert, Button, Group, NumberInput, Paper, Stack, Text } from "@mantine/core";
import { useState, type FormEvent } from "react";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { scalePatch, type ScaleSupport } from "./scale";

/**
 * replicas の数を変える（kubectl scale と同じ）。エディタのマニフェストから送り先（apiVersion、kind、名前、namespace）を
 * 読み、spec.replicas だけを patch で送る。エディタの中身は変えない。使えない種類では、フォームの代わりに理由を出す。
 */
export function ScaleForm({
  support,
  manifest,
  disabled,
  onScale,
}: {
  support: ScaleSupport;
  manifest: string;
  disabled: boolean;
  /** 作った patch を、操作 patch で送る。 */
  onScale: (patch: string) => void;
}) {
  const [replicas, setReplicas] = useState<number | string>(1);
  const [error, setError] = useState<string>();
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    const r = scalePatch(manifest, typeof replicas === "number" ? replicas : Number.NaN);
    if (!r.ok) {
      setError(r.message);
      return;
    }
    setError(undefined);
    onScale(r.patch);
  };
  if (!support.ok) {
    return (
      <Text size="xs" c="dimmed">
        replicas の数の変更（scale）は使えません。{support.reason}
      </Text>
    );
  }
  return (
    <Paper withBorder p="sm" radius="sm">
      <form aria-label="replicas の数を変える" onSubmit={onSubmit}>
        <Stack gap="xs">
          <Text size="sm" fw={600}>
            replicas の数を変える（scale）
          </Text>
          <Text size="xs" c="dimmed">
            エディタのマニフェストの名前と namespace のオブジェクトに、spec.replicas だけを patch で送ります。
            {support.note}
          </Text>
          <Group align="flex-end" gap="sm">
            <NumberInput
              label="replicas"
              size="xs"
              min={0}
              allowDecimal={false}
              value={replicas}
              onChange={setReplicas}
              w={120}
            />
            <Button
              leftSection={<Glyph icon={actionIcons.scale} size="small" />}
              type="submit"
              size="xs"
              variant="default"
              disabled={disabled}
            >
              scale
            </Button>
          </Group>
          {error ? (
            <Alert color="danger" aria-label="scale のエラー">
              {error}
            </Alert>
          ) : null}
        </Stack>
      </form>
    </Paper>
  );
}
