import {
  Anchor,
  Box,
  Button,
  Grid,
  Group,
  NativeSelect,
  Paper,
  Radio,
  Stack,
  Stepper,
  Text,
  Title,
} from "@mantine/core";
import { useEffect, useEffectEvent, useMemo, useRef, useState, type FormEvent } from "react";
import { Link, useSearchParams } from "react-router";
import type { ObjectKind } from "../../gen/ui/v1/ui_pb";
import { EmptyState } from "../../ui/EmptyState";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { SidePanelLayout } from "../../ui/SidePanelLayout";
import { useApi } from "../../api/ApiProvider";
import { ExplainPanel } from "../explain/ExplainPanel";
import { usageQuery } from "../explain/usage";
import { useDefinition } from "../explain/useDefinition";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { goalParam, goalUrl } from "../goal/goals";
import { PausedRecordingNote } from "../trace/PausedRecordingNote";
import { RecordingEndNote } from "../trace/RecordingEndNote";
import { traceUrl } from "../trace/traceList";
import { useRecording, type RecordingStatus } from "../trace/useRecording";
import { OverheadMeasure } from "../overhead/OverheadMeasure";
import { useOverheadMeasurement } from "../overhead/useOverheadMeasurement";
import { Loading } from "../../ui/Loading";
import { ManifestForm } from "./ManifestForm";
import { scaleSupport } from "./scale";
import { ScaleForm } from "./ScaleForm";
import {
  clampStep,
  lastStep,
  recordingModes,
  submitSteps,
  yamlStepBlock,
  type RecordingMode,
  type StepBlock,
} from "./steps";
import { CaptureSpaceNotice } from "../capture/CaptureSpaceNotice";
import { shortComponents } from "../capture/captureSpace";
import { type CaptureSpace, useCaptureSpace } from "../capture/useCaptureSpace";
import { SubmissionView } from "./SubmissionView";
import { kindKey, kindLabel, kindOfManifest, operations, type Operation } from "./submit";
import { useKindTemplate, type KindTemplate } from "./useKindTemplate";
import { useObjectKinds, type KindList } from "./useObjectKinds";
import { useSubmission, type Submission } from "./useSubmission";
import { useSubmitGoal, type SubmitGoal } from "./useSubmitGoal";
import { YamlEditor } from "./YamlEditor";
import { FailureAlert } from "../../ui/FailureAlert";
import type { FailureNotice } from "../../api/failure";

/**
 * データの送信。「YAML を書く」「記録のしかたを選ぶ」「送る」の3つの手順に分け、一度に1つだけ出す（Stepper、
 * docs/decisions/0022-ui-goal-motion-look.md）。種類を選ぶとテンプレートをエディタに読み込む。CRD の種類も同じに扱う。
 * 種類を選び直すと、エディタの中身はその種類のテンプレートに入れ替わる。
 * YAML のエディタとフォームは、どちらも同じ YAML の文字（manifest）を編集する。フォームは YAML から読んで出すので、
 * 片方の変更はもう片方にそのまま出る。マニフェストと選んだものはこのページが持つので、手順を行き来しても残る。
 * 記録のしかたで「送って記録する」を選ぶと、選んだ操作（作成、更新、削除、patch、apply）で送る。
 * 「追跡のオーバーヘッドを測る」を選ぶと、同じマニフェストでオーバーヘッドを測る（OverheadMeasure）。
 * ゴールのページから開くと（URL の goal）、ゴールの「送る YAML」を読み込み、記録したトレースをそのゴールに入れる
 * （docs/decisions/0031-goal-store.md の「トレースをゴールに結ぶ」）。
 * 選んだ種類の説明（説明パネル）は横のパネルに出し、YAML を書きながら読めるようにする。
 */
export function SubmitPage() {
  const [params] = useSearchParams();
  const goalId = params.get(goalParam) ?? "";
  const goal = useSubmitGoal(goalId);
  const list = useObjectKinds();
  const [selected, setSelected] = useState<ObjectKind>();
  const [manifest, setManifest] = useState("");
  const [operation, setOperation] = useState<Operation>("create");
  const [mode, setMode] = useState<RecordingMode>("record");
  const [step, setStep] = useState(0);
  const { template, load } = useKindTemplate(setManifest);
  const { submission, submit } = useSubmission(goalId);
  const captureSpace = useCaptureSpace(goalId);
  const recording = useRecording({ active: selected !== undefined || submission.state !== "idle" });
  const measurement = useOverheadMeasurement();
  const recordingBusy = recording.status.state === "recording";
  // オーバーヘッドを測っている途中は、測るための送信と混ざらないよう送信を待つ。
  const busy = recordingBusy || measurement.status.state === "running";
  // 送信で記録が始まるので、送信が終わったらすぐ読み直す（間隔を待たずに送信を待たせ、トレースへのリンクを出す）。失敗した
  // ときも、始めた記録を終えたか、前からの記録が続いているかを出す。
  const refreshRecording = useEffectEvent(recording.refresh);
  // 送信で消したり取ったりするので、スナップショットの空きの見積もりも読み直す。記録を始められずに送らなかったときも、その前に
  // 消していることがある。
  const reloadCaptureSpace = useEffectEvent(captureSpace.reload);
  useEffect(() => {
    if (submission.state !== "idle" && submission.state !== "submitting") {
      refreshRecording();
      reloadCaptureSpace();
    }
  }, [submission]);
  const block = useMemo(() => yamlStepBlock(selected !== undefined, manifest), [selected, manifest]);
  const moveTo = (s: number) => setStep(clampStep(s));

  const choose = (kind: ObjectKind) => {
    setSelected(kind);
    load(kind);
  };
  // ゴールの「送る YAML」を、まだ何も書いていなければ一度だけ読み込み、合う種類を選ぶ（テンプレートで上書きしない）。
  const prefilled = useRef(false);
  const prefill = useEffectEvent((object: string) => {
    prefilled.current = true;
    if (object.trim() === "" || manifest !== "" || list.state !== "loaded") {
      return;
    }
    setManifest(object);
    const kind = kindOfManifest(object, list.kinds);
    if (kind) {
      setSelected(kind);
      load(kind, { keepManifest: true });
    }
  });
  const goalObject = goal.state === "loaded" ? goal.goal?.object : undefined;
  useEffect(() => {
    if (!prefilled.current && goalObject !== undefined && list.state === "loaded") {
      prefill(goalObject);
    }
  }, [goalObject, list.state]);
  const steps = (
    <Stack component="section" gap="md" pr="xs">
      <Title order={1} size="h2">
        データの送信
      </Title>
      <GoalNotice goalId={goalId} goal={goal} />
      <Stepper active={step} onStepClick={moveTo} allowNextStepsSelect={!block} size="sm" aria-label="送信の手順">
        <Stepper.Step label={submitSteps[0]} aria-current={step === 0 ? "step" : undefined}>
          <YamlStep
            list={list}
            selected={selected}
            onChoose={choose}
            template={template}
            manifest={manifest}
            onChange={setManifest}
          />
        </Stepper.Step>
        <Stepper.Step label={submitSteps[1]} aria-current={step === 1 ? "step" : undefined}>
          <RecordingModePicker value={mode} onChange={setMode} />
        </Stepper.Step>
        <Stepper.Step label={submitSteps[2]} aria-current={step === 2 ? "step" : undefined}>
          {mode === "overhead" ? (
            <OverheadMeasure manifest={manifest} busy={recordingBusy} measurement={measurement} />
          ) : (
            <SendStep
              selected={selected}
              template={template}
              manifest={manifest}
              operation={operation}
              onOperationChange={setOperation}
              busy={busy}
              submission={submission}
              submit={submit}
              recording={recording}
              captureSpace={captureSpace.space}
            />
          )}
        </Stepper.Step>
      </Stepper>
      <StepButtons step={step} block={block} onMove={moveTo} />
    </Stack>
  );
  return (
    <SidePanelLayout id="submit" main={steps} side={<KindExplanation selected={selected} template={template} />} />
  );
}

/** 種類の Go の型を探すコンポーネント（usecase.KindComponent）。k8s.io/api は kubernetes のリポジトリにある。 */
const kindComponent = "kube-apiserver";

/**
 * 横のパネルに出す、選んだ種類の説明。概要は種類の説明、定義は種類の Go の型の位置、フィールドは GetKind の
 * スキーマ。
 */
function KindExplanation({ selected, template }: { selected: ObjectKind | undefined; template: KindTemplate }) {
  const { sources } = useApi();
  const definition = useDefinition(selected ? kindKey(selected) : undefined, kindComponent, (signal) =>
    sources.findKindDefinition({ kind: selected }, { signal }),
  );
  if (!selected) {
    return <EmptyState>種類を選ぶと、その種類の説明が出ます。</EmptyState>;
  }
  if (template.state !== "loaded") {
    return template.state === "loading" ? <Loading>説明を取得中</Loading> : null;
  }
  const label = kindLabel(selected);
  return (
    <Stack gap="sm" pl="xs">
      <Title order={2} size="h4" ff="monospace">
        {label}
      </Title>
      <ExplainPanel
        label={`${label} の説明`}
        overview={
          <Text size="sm" style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
            {template.schema.description || "説明はありません。"}
          </Text>
        }
        definition={definition}
        fields={template.schema}
        related={{
          key: kindKey(selected),
          component: kindComponent,
          subject: { type: "kind", name: selected.kind },
          find: (signal) => sources.findNameReferences({ subject: { case: "kind", value: selected } }, { signal }),
        }}
        usage={usageQuery(sources, kindKey(selected), kindComponent, { case: "kind", value: selected })}
      />
    </Stack>
  );
}

/** ゴールのページから開いたときの、記録したトレースを入れるゴールの通知。ゴールなしで開いたときは何も出さない。 */
function GoalNotice({ goalId, goal }: { goalId: string; goal: SubmitGoal }) {
  if (goalId === "") {
    return null;
  }
  switch (goal.state) {
    case "loading":
      return <Loading>ゴールを取得中</Loading>;
    case "failed":
      return <FailureAlert failure={goal.failure} label="ゴールを読めませんでした" />;
    case "loaded":
      return (
        <Paper withBorder p="sm" radius="sm" aria-label="記録を入れるゴール">
          <Group gap="xs" wrap="wrap">
            <Text size="sm" style={{ overflowWrap: "anywhere" }}>
              記録したトレースは、ゴール「{goal.goal?.title ?? goalId}」に入ります。
            </Text>
            <Anchor component={Link} to={goalUrl(goalId)} size="sm">
              ゴールに戻る
            </Anchor>
          </Group>
        </Paper>
      );
  }
}

/**
 * YAML を書く手順。種類を選んでテンプレートを読み込み、エディタとフォームで同じマニフェストを編集する。
 * フォームのフィールドで Enter を押しても送信しないよう、送信の form はこの手順に置かない。
 */
function YamlStep({
  list,
  selected,
  onChoose,
  template,
  manifest,
  onChange,
}: {
  list: KindList;
  selected: ObjectKind | undefined;
  onChoose: (kind: ObjectKind) => void;
  template: KindTemplate;
  manifest: string;
  onChange: (manifest: string) => void;
}) {
  const schema = template.state === "loaded" ? template.schema : undefined;
  return (
    <Stack gap="md">
      <KindPicker list={list} selected={selected} onChoose={onChoose} />
      {template.state === "loading" ? <Loading>テンプレートを取得中</Loading> : null}
      {template.state === "error" ? <FailureAlert failure={template.failure} /> : null}
      {selected ? (
        <Grid gap="md">
          <Grid.Col span={{ base: 12, md: 7 }}>
            <Paper withBorder p="sm" radius="sm">
              <YamlEditor
                label="マニフェスト"
                value={manifest}
                onChange={onChange}
                schema={schema}
                schemaId={kindKey(selected)}
              />
            </Paper>
          </Grid.Col>
          <Grid.Col span={{ base: 12, md: 5 }}>
            <ManifestForm label="フォーム" value={manifest} onChange={onChange} schema={schema} />
          </Grid.Col>
        </Grid>
      ) : null}
    </Stack>
  );
}

/**
 * 送って記録する手順。選んだ操作で送り、記録の途中なら送信を待つ。spec.replicas を持つ種類なら scale も送れる。
 * 送信の進み具合と結果もここに出す。
 */
function SendStep({
  selected,
  template,
  manifest,
  operation,
  onOperationChange,
  busy,
  submission,
  submit,
  recording,
  captureSpace,
}: {
  selected: ObjectKind | undefined;
  template: KindTemplate;
  manifest: string;
  operation: Operation;
  onOperationChange: (op: Operation) => void;
  busy: boolean;
  submission: Submission;
  submit: (operation: Operation, manifest: string, withoutRecording?: boolean, evictCaptures?: boolean) => void;
  recording: ReturnType<typeof useRecording>;
  captureSpace: CaptureSpace;
}) {
  const sending = submission.state === "submitting";
  // 空きが足りないと警告を出したときは、そのまま送ると、記録を始める直前に古いスナップショットを消す。
  const evict = captureSpace.state === "loaded" && shortComponents(captureSpace.components).length > 0;
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    submit(operation, manifest, false, evict);
  };
  return (
    <Stack gap="md">
      <Paper withBorder p="sm" radius="sm">
        <form aria-label="送信" onSubmit={onSubmit}>
          <Stack gap="sm">
            <Group justify="space-between" align="flex-end" gap="sm">
              <OperationPicker value={operation} onChange={onOperationChange} />
              <Button
                leftSection={<Glyph icon={actionIcons.send} />}
                type="submit"
                disabled={busy || sending || manifest.trim() === ""}
              >
                送信
              </Button>
            </Group>
            <RecordingNotice status={recording.status} stop={recording.stop} stopError={recording.stopError} />
          </Stack>
        </form>
      </Paper>
      <CaptureSpaceNotice space={captureSpace} />
      {selected ? (
        <ScaleForm
          support={scaleSupport(template)}
          manifest={manifest}
          disabled={busy || sending}
          onScale={(patch) => submit("patch", patch, false, evict)}
        />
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
 * 前と次の手順へ移るボタン。最初の手順に「戻る」はなく、最後の手順に「次へ」はない。block があれば「次へ」を押せなくし、
 * その理由をボタンの上に出す。
 */
function StepButtons({
  step,
  block,
  onMove,
}: {
  step: number;
  block: StepBlock | undefined;
  onMove: (step: number) => void;
}) {
  const buttons = (
    <Group justify="space-between" gap="sm">
      {step > 0 ? (
        <Button leftSection={<Glyph icon={actionIcons.back} />} variant="default" onClick={() => onMove(step - 1)}>
          戻る
        </Button>
      ) : (
        <span />
      )}
      {step < lastStep ? (
        <Button
          rightSection={<Glyph icon={actionIcons.next} />}
          onClick={() => onMove(step + 1)}
          disabled={block !== undefined}
        >
          次へ
        </Button>
      ) : null}
    </Group>
  );
  return (
    <Stack gap="xs">
      {block ? (
        <Box role="note" aria-label="次へ進めない理由">
          <Text size="sm">{block.reason}</Text>
          <ErrorDetail text={block.detail} />
        </Box>
      ) : null}
      {buttons}
    </Stack>
  );
}

/** 記録のしかたを選ぶ。関数ごとの記録の詳しさは、詳しく記録する関数のページで選ぶので、そこへのリンクを添える。 */
function RecordingModePicker({ value, onChange }: { value: RecordingMode; onChange: (mode: RecordingMode) => void }) {
  return (
    <Stack gap="sm">
      <Radio.Group
        label="記録のしかた"
        name="recording-mode"
        value={value}
        onChange={(v) => {
          const mode = recordingModes.find((m) => m.value === v);
          if (mode) {
            onChange(mode.value);
          }
        }}
      >
        <Stack gap="sm" mt="xs">
          {recordingModes.map((m) => (
            <Radio key={m.value} value={m.value} label={m.label} description={m.note} />
          ))}
        </Stack>
      </Radio.Group>
      <Text size="sm" c="dimmed">
        関数の値をどこまで詳しく記録するかは、
        <Anchor component={Link} to="/detailed-functions" inherit>
          詳しく記録する関数
        </Anchor>
        のページで選べます。
      </Text>
    </Stack>
  );
}

/**
 * 記録の途中なら、記録が終わるまで送信を待つことと、止めるボタンを出す。記録していなければ、最後の記録が終わった理由を出す。記録の途中に送ると、2つ目以降の送信は
 * 1つ目の記録に入り、送信したデータに関係しない処理として隠れる（1回の送信を1つのトレースにするため）。
 */
function RecordingNotice({
  status,
  stop,
  stopError,
}: {
  status: RecordingStatus;
  stop: () => void;
  stopError: FailureNotice | undefined;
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
            <Button leftSection={<Glyph icon={actionIcons.stopRecording} />} variant="default" onClick={stop}>
              記録を止める
            </Button>
          </Group>
          <PausedRecordingNote />
        </Paper>
      ) : null}
      {status.state === "idle" && status.last ? <RecordingEndNote end={status.last} linkToTrace /> : null}
      <FailureAlert failure={stopError} />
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
      return <FailureAlert failure={list.failure} />;
    case "loaded":
      if (list.kinds.length === 0) {
        return (
          <EmptyState kind="reason">送信できる種類がありません。クラスタが動いているか確かめてください。</EmptyState>
        );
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
