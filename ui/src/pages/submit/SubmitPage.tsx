import { Alert, Anchor, Button, Grid, Group, NativeSelect, Paper, Radio, Stack, Text, Title } from "@mantine/core";
import { useEffect, useEffectEvent, useState, type FormEvent } from "react";
import { Link } from "react-router";
import type { ObjectKind } from "../../gen/ui/v1/ui_pb";
import { traceUrl } from "../trace/traceList";
import { useRecording, type RecordingStatus } from "../trace/useRecording";
import { OverheadMeasure } from "../overhead/OverheadMeasure";
import { useOverheadMeasurement } from "../overhead/useOverheadMeasurement";
import { Loading } from "../component/Loading";
import { ManifestForm } from "./ManifestForm";
import { canScale } from "./scale";
import { ScaleForm } from "./ScaleForm";
import { SubmissionView } from "./SubmissionView";
import { kindKey, kindLabel, operations, type Operation } from "./submit";
import { useKindTemplate } from "./useKindTemplate";
import { useObjectKinds, type KindList } from "./useObjectKinds";
import { useSubmission } from "./useSubmission";
import { YamlEditor } from "./YamlEditor";

/**
 * データの送信。種類を選ぶとテンプレートをエディタに読み込み、編集した YAML を、選んだ操作（作成、更新、削除、patch、apply）で
 * 送信する。CRD の種類も同じに扱う。種類を選び直すと、エディタの中身はその種類のテンプレートに入れ替わる。
 * YAML のエディタとフォームは、どちらも同じ YAML の文字（manifest）を編集する。フォームは YAML から読んで出すので、
 * 片方の変更はもう片方にそのまま出る。
 * 同じマニフェストで、追跡のオーバーヘッドも測れる（OverheadMeasure）。
 */
export function SubmitPage() {
  const list = useObjectKinds();
  const [selected, setSelected] = useState<ObjectKind>();
  const [manifest, setManifest] = useState("");
  const [operation, setOperation] = useState<Operation>("create");
  const { template, load } = useKindTemplate(setManifest);
  const { submission, submit } = useSubmission();
  const recording = useRecording({ active: selected !== undefined || submission.state !== "idle" });
  const measurement = useOverheadMeasurement();
  const recordingBusy = recording.status.state === "recording";
  // オーバーヘッドを測っている途中は、測るための送信と混ざらないよう送信を待つ。
  const busy = recordingBusy || measurement.status.state === "running";
  // 送信で記録が始まるので、送信が終わったらすぐ読み直す（間隔を待たずに送信を待たせ、トレースへのリンクを出す）。
  const refreshRecording = useEffectEvent(recording.refresh);
  useEffect(() => {
    if (submission.state === "done") {
      refreshRecording();
    }
  }, [submission]);
  const schema = template.state === "loaded" ? template.schema : undefined;

  const choose = (kind: ObjectKind) => {
    setSelected(kind);
    load(kind);
  };
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    submit(operation, manifest);
  };

  return (
    <Stack component="section" gap="md">
      <Title order={1} size="h2">
        データの送信
      </Title>
      <KindPicker list={list} selected={selected} onChoose={choose} />
      {template.state === "loading" ? <Loading>テンプレートを取得中</Loading> : null}
      {template.state === "error" ? <Alert color="danger">{template.message}</Alert> : null}
      {selected ? (
        <Grid gap="md">
          <Grid.Col span={{ base: 12, md: 7 }}>
            <Stack gap="md">
              <Paper withBorder p="sm" radius="sm">
                <form aria-label="送信" onSubmit={onSubmit}>
                  <Stack gap="sm">
                    <YamlEditor
                      label="マニフェスト"
                      value={manifest}
                      onChange={setManifest}
                      schema={schema}
                      schemaId={kindKey(selected)}
                    />
                    <Group justify="space-between" align="flex-end" gap="sm">
                      <OperationPicker value={operation} onChange={setOperation} />
                      <Button
                        type="submit"
                        disabled={busy || submission.state === "submitting" || manifest.trim() === ""}
                      >
                        送信
                      </Button>
                    </Group>
                    <RecordingNotice status={recording.status} stop={recording.stop} stopError={recording.stopError} />
                  </Stack>
                </form>
              </Paper>
              {canScale(selected) ? (
                <ScaleForm
                  manifest={manifest}
                  disabled={busy || submission.state === "submitting"}
                  onScale={(patch) => submit("patch", patch)}
                />
              ) : null}
              <OverheadMeasure manifest={manifest} busy={recordingBusy} measurement={measurement} />
            </Stack>
          </Grid.Col>
          <Grid.Col span={{ base: 12, md: 5 }}>
            {/* フォームのフィールドで Enter を押しても送信しないよう、送信の form の外に置く。 */}
            <ManifestForm label="フォーム" value={manifest} onChange={setManifest} schema={schema} />
          </Grid.Col>
        </Grid>
      ) : null}
      <SubmissionView
        submission={submission}
        recording={recording.status}
        resendWithoutRecording={(s) => submit(s.operation, s.manifest, true)}
      />
    </Stack>
  );
}

/**
 * 記録の途中なら、記録が終わるまで送信を待つことと、止めるボタンを出す。記録の途中に送ると、2つ目以降の送信は
 * 1つ目の記録に入り、送信したデータに関係しない処理として隠れる（1回の送信を1つのトレースにするため）。
 */
function RecordingNotice({
  status,
  stop,
  stopError,
}: {
  status: RecordingStatus;
  stop: () => void;
  stopError: string | undefined;
}) {
  return (
    <>
      {status.state === "recording" ? (
        <Paper aria-label="記録の状態" p="xs" radius="sm" bg="var(--mantine-color-info-light)">
          <Group justify="space-between" gap="xs">
            <Text size="sm" style={{ flex: "1 1 20em" }}>
              記録中です（
              <Anchor component={Link} to={traceUrl(status.traceId)} inherit>
                トレース {status.traceId}
              </Anchor>
              ）。続けて送ると同じトレースに入るので、記録が終わるまで送信を待ちます。
            </Text>
            <Button variant="default" onClick={stop}>
              記録を止める
            </Button>
          </Group>
        </Paper>
      ) : null}
      {stopError ? <Alert color="danger">{stopError}</Alert> : null}
    </>
  );
}

function KindPicker({
  list,
  selected,
  onChoose,
}: {
  list: KindList;
  selected: ObjectKind | undefined;
  onChoose: (kind: ObjectKind) => void;
}) {
  switch (list.state) {
    case "loading":
      return <Loading>種類を取得中</Loading>;
    case "failed":
      return <Alert color="danger">{list.message}</Alert>;
    case "loaded":
      if (list.kinds.length === 0) {
        return <Text size="sm">送信できる種類がありません。クラスタが動いているか確かめてください。</Text>;
      }
      return (
        <NativeSelect
          label="種類"
          size="xs"
          maw={360}
          value={selected ? kindKey(selected) : ""}
          onChange={(e) => {
            const kind = list.kinds.find((k) => kindKey(k) === e.currentTarget.value);
            if (kind) {
              onChoose(kind);
            }
          }}
          data={[
            { value: "", label: "種類を選んでください", disabled: true },
            ...list.kinds.map((k) => ({ value: kindKey(k), label: kindLabel(k) })),
          ]}
        />
      );
  }
}

function OperationPicker({ value, onChange }: { value: Operation; onChange: (op: Operation) => void }) {
  const note = operations.find((o) => o.value === value)?.note;
  return (
    <Radio.Group
      description={note}
      label="操作"
      name="operation"
      size="xs"
      value={value}
      onChange={(v) => {
        const op = operations.find((o) => o.value === v);
        if (op) {
          onChange(op.value);
        }
      }}
    >
      <Group gap="md" mt={4}>
        {operations.map((op) => (
          <Radio key={op.value} value={op.value} label={op.label} />
        ))}
      </Group>
    </Radio.Group>
  );
}
