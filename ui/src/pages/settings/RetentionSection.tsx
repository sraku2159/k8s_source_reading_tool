import { Alert, Anchor, Button, Code, Group, List, Paper, Stack, Text, TextInput, Title } from "@mantine/core";
import type { Duration } from "@bufbuild/protobuf/wkt";
import { useState, type FormEvent } from "react";
import { Link } from "react-router";
import { useApi } from "../../api/ApiProvider";
import type { FailureNotice } from "../../api/failure";
import { formatDateTime } from "../../api/timestamp";
import {
  TraceRetentionSource,
  type PreviewTraceRetentionResponse,
  type SetTraceRetentionResponse,
  type TraceRetentionSetting,
} from "../../gen/ui/v1/settings_pb";
import type { TraceSummary } from "../../gen/ui/v1/ui_pb";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { FailureAlert } from "../../ui/FailureAlert";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { UnreadableNotice } from "../../ui/UnreadableNotice";
import { describeKeepingTime } from "../trace/retention";
import { traceLabel, traceUrl } from "../trace/traceList";
import {
  cannotShorten,
  changeLabel,
  dayRange,
  daysToDuration,
  describeChanged,
  describeChangeError,
  describeCurrent,
  describePreview,
  parseDays,
} from "./retention";

/** 確かめている変更。after がなければ、保存した値をやめてデフォルトに戻す。 */
interface Plan {
  after: Duration | undefined;
  preview: PreviewTraceRetentionResponse;
}

/** 終えた変更。 */
interface Changed {
  after: Duration | undefined;
  result: SetTraceRetentionResponse;
}

/**
 * トレースを残す日数を変える。短くすると古いトレースがすぐに消えるので、消えるものを見せて確かめてから変える。起動オプションで
 * 指定されているときも、ボタンは隠さずに無効にして表示し、理由を書く。
 */
export function RetentionSection({ setting, onChanged }: { setting: TraceRetentionSetting; onChanged: () => void }) {
  const { toolSettings } = useApi();
  const [text, setText] = useState("");
  const [inputError, setInputError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [plan, setPlan] = useState<Plan>();
  const [changed, setChanged] = useState<Changed>();
  const [failure, setFailure] = useState<FailureNotice>();
  const fixed = setting.source === TraceRetentionSource.OPTION;
  const range = dayRange(setting);

  const start = (action: string, run: () => Promise<void>, settled?: () => void) => {
    setBusy(true);
    setPlan(undefined);
    setChanged(undefined);
    setFailure(undefined);
    void run()
      .catch((err: unknown) => setFailure(describeChangeError(action, err)))
      .finally(() => {
        setBusy(false);
        settled?.();
      });
  };
  const check = (after: Duration | undefined) =>
    start("消えるトレースの確認", async () =>
      setPlan({ after, preview: await toolSettings.previewTraceRetention({ after }) }),
    );
  // 応答が届かなくても変わっていることがあるので、失敗しても読み直す。
  const change = ({ after, preview }: Plan) =>
    start(
      "トレースを残す日数の変更",
      async () => {
        const confirmedTraceIds = preview.expired.map((t) => t.id);
        const result = await toolSettings.setTraceRetention({ after, confirmedTraceIds });
        setChanged({ after: preview.after, result });
        setText("");
      },
      onChanged,
    );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const days = parseDays(text, range);
    setInputError(days.ok ? undefined : days.message);
    if (days.ok) {
      check(daysToDuration(days.value));
    }
  };

  return (
    <Paper withBorder p="md" radius="sm" component="section" aria-label="トレースを残す日数">
      <Stack gap="sm">
        <Title order={2} size="h3">
          トレースを残す日数
        </Title>
        <Text size="sm">
          いまの値: <strong>{describeCurrent(setting)}</strong>
        </Text>
        <Text size="sm" c="dimmed" maw={720}>
          別のバージョンの Kubernetes
          で記録すると、それまでのバージョンのトレースは、その日から「いまの値」の日数がたつと消えます。トレースと一緒に取ったスナップショットも消えます。最も新しく記録したバージョンのトレースと、ゴールに結んだトレースは消えません。
        </Text>
        <SettingNotice setting={setting} />
        <form aria-label="トレースを残す日数の変更" onSubmit={submit}>
          <Group align="flex-start" gap="sm">
            <TextInput
              label="変えたあとの日数"
              description={`${range.min} から ${range.max} まで`}
              inputMode="numeric"
              value={text}
              disabled={fixed || busy}
              error={inputError}
              onChange={(e) => {
                setText(e.currentTarget.value);
                setInputError(undefined);
                setPlan(undefined);
              }}
            />
            <Stack gap={4} pt={46}>
              <Group gap="sm">
                <Button type="submit" disabled={fixed} loading={busy}>
                  消えるトレースを確かめる
                </Button>
                <Button
                  variant="default"
                  leftSection={<Glyph icon={actionIcons.undo} />}
                  disabled={fixed || busy || setting.source === TraceRetentionSource.DEFAULT}
                  onClick={() => check(undefined)}
                >
                  {setting.defaultAfter
                    ? `デフォルト（${describeKeepingTime(setting.defaultAfter)}）に戻す`
                    : "デフォルトに戻す"}
                </Button>
              </Group>
              <Text size="xs" c="dimmed">
                どちらのボタンも、消えるトレースを先に表示します。次に出る確認のボタンを押すまで、日数は変わりません。
              </Text>
            </Stack>
          </Group>
        </form>
        {plan ? (
          <PlanPanel
            plan={plan}
            blocked={cannotShorten(setting, plan.preview)}
            onChange={() => change(plan)}
            onCancel={() => setPlan(undefined)}
          />
        ) : null}
        {changed ? <ChangedNotice changed={changed} /> : null}
        <FailureAlert failure={failure} />
      </Stack>
    </Paper>
  );
}

/** 起動オプションで指定されているときと、保存した値を読めないときの知らせ。 */
function SettingNotice({ setting }: { setting: TraceRetentionSetting }) {
  switch (setting.source) {
    case TraceRetentionSource.OPTION:
      return (
        <Alert color="info" title="起動オプションで指定されています">
          この画面から変えるには、<Code>-trace-retention</Code> を付けずに起動し直してください。
          {setting.saved
            ? `付けずに起動すると、この画面で前に保存した ${describeKeepingTime(setting.saved)}になります。`
            : null}
        </Alert>
      );
    case TraceRetentionSource.UNREADABLE:
      return (
        <Alert color="warning" title="保存した日数を読めませんでした">
          保存した日数より早くトレースを消さないように、保存できる最長の日数で残しています。日数を保存し直すと、その日数に変わります。
          <ErrorDetail text={setting.problem} />
        </Alert>
      );
    default:
      return null;
  }
}

/** 変えると消えるものと、変えるボタン。blocked は、変えられない理由。あれば、ボタンを無効にして理由を出す。 */
function PlanPanel({
  plan,
  blocked,
  onChange,
  onCancel,
}: {
  plan: Plan;
  blocked: string | undefined;
  onChange: () => void;
  onCancel: () => void;
}) {
  const { preview } = plan;
  const deletes = preview.expired.length > 0;
  return (
    <Paper
      aria-label="変更の確認"
      role="group"
      p="sm"
      radius="sm"
      withBorder
      bg={deletes ? "var(--mantine-color-danger-light)" : undefined}
    >
      <Stack gap="xs">
        {(blocked ? [blocked] : describePreview(preview)).map((line) => (
          <Text key={line} size="sm">
            {line}
          </Text>
        ))}
        {deletes ? <ExpiredTraces traces={preview.expired} /> : null}
        <UnreadableNotice items={preview.unreadable} />
        <Group gap="xs">
          <Button
            color={deletes ? "danger" : undefined}
            leftSection={<Glyph icon={deletes ? actionIcons.remove : actionIcons.save} />}
            disabled={blocked !== undefined}
            onClick={onChange}
          >
            {changeLabel(preview)}
          </Button>
          <Button variant="default" onClick={onCancel}>
            やめる
          </Button>
        </Group>
      </Stack>
    </Paper>
  );
}

/** 消えるトレースの一覧。多いときは、中だけをスクロールする。 */
function ExpiredTraces({ traces }: { traces: readonly TraceSummary[] }) {
  return (
    <List size="sm" aria-label="消えるトレース" mah={240} style={{ overflowY: "auto" }}>
      {traces.map((t) => (
        <List.Item key={t.id}>
          <Anchor component={Link} to={traceUrl(t.id)} viewTransition inherit>
            {traceLabel(t)}
          </Anchor>{" "}
          <Text component="span" size="xs" c="dimmed">
            {formatDateTime(t.startedAt)}
          </Text>
        </List.Item>
      ))}
    </List>
  );
}

function ChangedNotice({ changed: { after, result } }: { changed: Changed }) {
  return (
    <Alert color={result.failed.length > 0 ? "warning" : "success"} role="status">
      {describeChanged(after, result)}
      <ErrorDetail text={result.failed.map((f) => `${f.traceId}: ${f.error}`).join("\n")} />
    </Alert>
  );
}
