import { Alert, Button, Divider, Group, Paper, Stack, Text, TextInput, Title } from "@mantine/core";
import { Fragment, useState, type FormEvent } from "react";
import { useApi } from "../../api/ApiProvider";
import type { FailureNotice } from "../../api/failure";
import type { NumberSetting } from "../../gen/ui/v1/settings_pb";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { FailureAlert } from "../../ui/FailureAlert";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import {
  describeNumber,
  describeNumberError,
  numberSettingGroups,
  parseNumber,
  type NumberSettingText,
} from "./numberSettings";

/**
 * 整数1つで決まる設定を、まとまりごとに並べる。problem は、保存した設定を読めない理由。あれば、変える入力とボタンを無効にして理由を出す
 * （読めないまま保存すると、ほかの設定が消えるため）。daysFixed は、トレースを残す日数が起動オプションで決まっていて、画面から保存し直せないこと。
 */
export function NumberSettingSections({
  settings,
  problem,
  daysFixed,
  onChanged,
}: {
  settings: readonly NumberSetting[];
  problem: string;
  daysFixed: boolean;
  onChanged: () => void;
}) {
  const byId = new Map(settings.map((s) => [s.id, s]));
  return (
    <>
      {problem === "" ? null : (
        <Alert color="warning" title="保存した設定を読めませんでした">
          下の設定はデフォルトの値を使っていて、いまは変えられません。
          {daysFixed
            ? "起動オプション -trace-retention を付けずに起動し直してから、上の「トレースを残す日数」を保存し直してください。"
            : "上の「トレースを残す日数」を保存し直してください。"}
          保存し直すと、下の設定も変えられるようになります。
          <ErrorDetail text={problem} />
        </Alert>
      )}
      {numberSettingGroups.map(({ title, settings: texts }) => (
        <Paper key={title} withBorder p="md" radius="sm" component="section" aria-label={title}>
          <Stack gap="md">
            <Title order={2} size="h3">
              {title}
            </Title>
            {texts.map((text, i) => {
              const setting = byId.get(text.id);
              return setting ? (
                <Fragment key={text.id}>
                  {i > 0 ? <Divider /> : null}
                  <NumberRow text={text} setting={setting} blocked={problem !== ""} onChanged={onChanged} />
                </Fragment>
              ) : null;
            })}
          </Stack>
        </Paper>
      ))}
    </>
  );
}

/** 設定1つ。blocked なら、入力とボタンを無効にする。 */
function NumberRow({
  text: { id, label, unit, description, effect },
  setting,
  blocked,
  onChanged,
}: {
  text: NumberSettingText;
  setting: NumberSetting;
  blocked: boolean;
  onChanged: () => void;
}) {
  const { toolSettings } = useApi();
  const [input, setInput] = useState("");
  const [inputError, setInputError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState<string>();
  const [failure, setFailure] = useState<FailureNotice>();

  const change = async (value: number | undefined) => {
    setBusy(true);
    setDone(undefined);
    setFailure(undefined);
    try {
      await toolSettings.setNumberSetting({ id, value });
      setInput("");
      setDone(
        value === undefined
          ? `デフォルトの ${setting.defaultValue} ${unit}に戻しました。`
          : `${value} ${unit}に変えました。`,
      );
    } catch (err: unknown) {
      setFailure(describeNumberError(label, err));
    } finally {
      setBusy(false);
      // 応答が届かなくても変わっていることがあるので、失敗しても読み直す。
      onChanged();
    }
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const parsed = parseNumber(input, setting);
    setInputError(parsed.ok ? undefined : parsed.message);
    if (parsed.ok) {
      void change(parsed.value);
    }
  };

  return (
    <Stack gap="xs" role="group" aria-label={label}>
      <Title order={3} size="h5">
        {label}
      </Title>
      <Text size="sm">
        いまの値: <strong>{describeNumber(setting, unit)}</strong>
      </Text>
      <Text size="sm" c="dimmed" maw={720}>
        {description}
      </Text>
      <form onSubmit={submit}>
        <Group align="flex-start" gap="sm">
          <TextInput
            label={`変えたあとの値（${unit}）`}
            description={`${setting.min} から ${setting.max} まで`}
            inputMode="numeric"
            value={input}
            disabled={blocked || busy}
            error={inputError}
            onChange={(e) => {
              setInput(e.currentTarget.value);
              setInputError(undefined);
            }}
          />
          <Group gap="sm" pt={46}>
            <Button type="submit" leftSection={<Glyph icon={actionIcons.save} />} disabled={blocked} loading={busy}>
              保存
            </Button>
            <Button
              variant="default"
              leftSection={<Glyph icon={actionIcons.undo} />}
              disabled={blocked || busy || !setting.saved}
              onClick={() => void change(undefined)}
            >
              {`デフォルト（${setting.defaultValue} ${unit}）に戻す`}
            </Button>
          </Group>
        </Group>
      </form>
      <Text size="xs" c="dimmed">
        変えた値は、{effect}
      </Text>
      {done ? (
        <Alert color="success" role="status">
          {done}
        </Alert>
      ) : null}
      <FailureAlert failure={failure} />
    </Stack>
  );
}
