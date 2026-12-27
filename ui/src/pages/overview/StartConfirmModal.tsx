import { Alert, Button, Group, Loader, Radio, Stack, Table, Text } from "@mantine/core";
import { useState, type ReactNode } from "react";
import type { SourceReleases } from "../../gen/ui/v1/release_pb";
import type { ComponentPreview, ComponentState, DataPreview, RestoreProblem } from "../../gen/ui/v1/ui_pb";
import type { FailureNotice } from "../../api/failure";
import { isOpen, OperationNotice, useOperationGate } from "../../cluster/OperationGate";
import { ActionError } from "../../ui/ActionError";
import { AppModal } from "../../ui/AppModal";
import { ComponentCell } from "../../ui/ComponentCell";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { LeftOutOfRecordingNote } from "../component/LeftOutOfRecordingNote";
import { BuildSpaceNotice } from "../disk/BuildSpaceNotice";
import { ChangedSettings } from "./ChangedSettings";
import { withReset } from "./changedOptions";
import type { StartInput, VersionChange } from "./kubernetesVersion";
import type { LaunchChoice } from "./launchMode";
import { LaunchModePicker } from "./LaunchModePicker";
import { PlannedVersionSkew } from "./PlannedVersionSkew";
import { keptRecords, removedObjects } from "./resetData";
import {
  changedDataSources,
  dataRisk,
  describeBuild,
  describeDataSource,
  describeNotLocal,
  describeVersions,
  summarizeGo,
  summarizeStart,
} from "./startPreview";
import { StuckBeforeStart } from "./StuckBeforeStart";
import { UncheckedVersionNotice } from "./UncheckedVersionNotice";
import { useStartPreview } from "./useStartPreview";

/**
 * 起動の前の確認（docs/decisions/0036-dynamic-capabilities.md の「画面の流れ」の2、#842）。何をビルドし、何を起動し直し、
 * 残っているデータと変えた起動オプションがどうなるか、ディスクの空きが足りるかを出し、起動オプションの渡し方と、データと変えた起動オプションを
 * 残すかを選ばせる。見込みを読めなくても、どちらも残して起動することはできる。input は起動のし方の入力、onLaunchChange は渡し方を選んだとき、onStart は
 * 起動を選んだとき。releases は正式リリースの一覧、change は、最後の起動からのバージョンの変わり方。operation は進行中のクラスタの操作の名前（なければ空）で、
 * 終わって、利用者が内容を確かめ直すまで起動できないようにする（useOperationGate）。states はコンポーネントの今の状態。notRestored は、このツールを起動し直したあとに読み戻せなかったもの。starting は起動を始めるよう頼んでいる途中か、failure は始められなかった理由。
 */
export function StartConfirmModal({ opened, ...body }: { opened: boolean } & ConfirmProps) {
  return (
    <AppModal opened={opened} title="起動の前の確認" onClose={body.onClose}>
      <Confirm {...body} />
    </AppModal>
  );
}

interface ConfirmProps {
  input: StartInput;
  releases: readonly SourceReleases[];
  change: VersionChange;
  operation: string;
  states: readonly ComponentState[];
  notRestored: readonly RestoreProblem[];
  starting: boolean;
  failure: FailureNotice | undefined;
  onLaunchChange: (choice: LaunchChoice) => void;
  onStart: (resets: StartResets) => void;
  onClose: () => void;
}

/** 起動の前の確認で選ぶ、起動の前に元に戻すもの（StartInput の同じ名前の項目）。 */
export type StartResets = Pick<StartInput, "resetData" | "resetSettings">;

/** 確認の中身。閉じると消えるので、元に戻す選択は、開くたびに「残す」に戻る。 */
function Confirm({
  input,
  releases,
  change,
  operation,
  states,
  notRestored,
  starting,
  failure,
  onLaunchChange,
  onStart,
  onClose,
}: ConfirmProps) {
  const { version, pins = {}, launch, record } = input;
  const [resetData, setResetData] = useState(false);
  const [resetSettings, setResetSettings] = useState<string[]>([]);
  const gate = useOperationGate(operation);
  return (
    <>
      {/* 操作が終わると、動いているビルドと書き換えが変わっているので、見込みを読み直す。 */}
      <Preview
        key={operation}
        input={input}
        notRestored={notRestored}
        resetData={resetData}
        onResetDataChange={setResetData}
        resetSettings={resetSettings}
        onResetSettingsChange={setResetSettings}
      />
      {change === "none" ? null : (
        <Part title="前に記録したトレース">
          <Text size="sm">
            {change === "changed"
              ? "最後に起動したバージョンから変わります。"
              : "最後に起動したときのバージョンと同じかどうかは分かりません。"}
            起動するバージョンと違うバージョンで記録したトレースのうち、ゴールに結んでいないものは、起動するバージョンで記録を始めてから、決まった日数（デフォルトは
            7 日）がたつと消えます。残したいトレースは、ゴールに結んでください。
          </Text>
        </Part>
      )}
      <UncheckedVersionNotice sources={releases} version={version} pins={pins} />
      <BuildSpaceNotice />
      <StuckBeforeStart states={states} />
      <PlannedVersionSkew version={version} pins={pins} />
      <LaunchModePicker pins={pins} chosen={launch} disabled={false} onChange={onLaunchChange} />
      {record ? <Text size="sm">起動を最初から記録します。記録は「トレース」の一覧に入ります。</Text> : null}
      <LeftOutOfRecordingNote />
      <OperationNotice gate={gate} action="クラスタを起動できません" />
      <ActionError failure={failure} />
      <Group gap="xs" justify="flex-end">
        <Button variant="default" disabled={starting} onClick={onClose}>
          起動しない
        </Button>
        <Button
          data-autofocus
          color={resetData ? "danger" : undefined}
          disabled={!isOpen(gate)}
          loading={starting}
          onClick={() => onStart({ resetData, resetSettings })}
        >
          {resetData ? "データを消して起動" : "この内容で起動"}
        </Button>
      </Group>
    </>
  );
}

/** データを残すか消すかの選択と、選んだとき。 */
interface ResetChoice {
  resetData: boolean;
  onResetDataChange: (reset: boolean) => void;
}

interface PreviewProps extends ResetChoice {
  input: StartInput;
  notRestored: readonly RestoreProblem[];
  resetSettings: readonly string[];
  onResetSettingsChange: (reset: string[]) => void;
}

function Preview({ input, notRestored, resetSettings, onResetSettingsChange, ...reset }: PreviewProps) {
  const value = useStartPreview(input);
  switch (value.state) {
    case "loading":
      return (
        <Group gap="xs">
          <Loader size="sm" />
          <Text size="sm">何が起きるかを調べています。待たずに起動することもできます。</Text>
        </Group>
      );
    case "failed":
      return (
        <Alert color="neutral">
          何が起きるかを調べられませんでした。データと変えた起動オプションを残したまま、起動することはできます。
          <ErrorDetail text={value.failure.detail} />
        </Alert>
      );
    case "loaded":
      return (
        <>
          <Builds components={withReset(value.preview.components, resetSettings)} />
          <Part title="変えた起動オプション">
            <ChangedSettings
              components={value.preview.components}
              notRestored={notRestored}
              reset={resetSettings}
              onChange={onResetSettingsChange}
            />
          </Part>
          <Data data={value.preview.data} {...reset} />
        </>
      );
  }
}

/** 確認の1つのまとまり。見出しと中身を出す。 */
function Part({ title, children }: { title: string; children: ReactNode }) {
  return (
    <Stack component="section" gap="xs" aria-label={title}>
      <Text component="h3" size="sm" fw={600} m={0}>
        {title}
      </Text>
      {children}
    </Stack>
  );
}

function Builds({ components }: { components: readonly ComponentPreview[] }) {
  const summary = summarizeStart(components);
  const notLocal = describeNotLocal(components);
  return (
    <Part title="ビルドと起動">
      <Text size="sm">
        {summary.build}
        {summary.process}
      </Text>
      {notLocal === undefined ? null : (
        <Alert color="neutral" aria-label="手元にないソース">
          {notLocal}
        </Alert>
      )}
      <Table>
        {/* 見出しは折り返さない。文の列が長いと、「バージョン」が途中で折れて読みにくくなる。 */}
        <Table.Thead style={{ whiteSpace: "nowrap" }}>
          <Table.Tr>
            <Table.Th>コンポーネント</Table.Th>
            <Table.Th>バージョン</Table.Th>
            <Table.Th>ビルド</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {components.map((c) => (
            <Table.Tr key={c.component}>
              <ComponentCell name={c.component} />
              <Table.Td>{describeVersions(c)}</Table.Td>
              <Table.Td>{describeBuild(c)}</Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
      <GoVersions components={components} />
    </Part>
  );
}

/** ビルドに使う Go のうち、ソースに書かれたものと違うものと、その理由。まだ決まらないものも書く。 */
function GoVersions({ components }: { components: readonly ComponentPreview[] }) {
  const { replaced, undecided } = summarizeGo(components);
  return (
    <>
      {replaced.map(({ text, reason }) => (
        <Alert key={text} color="neutral" title="ソースに書かれたものと違う Go でビルドします">
          <Text size="sm">{text}</Text>
          <Text size="sm">{reason}</Text>
        </Alert>
      ))}
      {undecided.length > 0 ? (
        <Text size="sm">
          {undecided.join("、")} のビルドに使う Go のバージョンは、起動してソースを読むまで決まりません。
        </Text>
      ) : null}
    </>
  );
}

const resetToGoBack = "そのあとで前のバージョンに戻すには、データを消すことになります。";

function Data({ data, resetData, onResetDataChange }: { data: readonly DataPreview[] } & ResetChoice) {
  if (data.length === 0) {
    return (
      <Part title="残っているデータ">
        <Text size="sm">残っているデータはありません。空の状態から起動します。</Text>
      </Part>
    );
  }
  const names = data.map((d) => d.component).join("、");
  // どのソースのバージョンが変わるか。データを書いたソースを記録していなければ、データを持つコンポーネントの名前で書く。
  const changed = changedDataSources(data).join(" と ") || names;
  const risk = dataRisk(data);
  const details = (
    <Stack gap="xs">
      {data.flatMap((d) => [
        ...d.sources.map((s) => (
          <Text key={`${d.component} ${s.source}`} size="sm">
            {describeDataSource(s).text}
          </Text>
        )),
        ...(d.incomplete
          ? [
              <Text key={`${d.component} incomplete`} size="sm">
                {d.component}{" "}
                には、どのバージョンが書いたかを記録していないデータもあります。起動するバージョンより新しいバージョンが書いていると、読めずに起動や処理に失敗することがあります。
              </Text>,
            ]
          : []),
      ])}
    </Stack>
  );
  return (
    <Part title="残っているデータ">
      <Radio.Group
        label={`${names} のデータ`}
        name="reset-data"
        value={resetData ? "reset" : "keep"}
        onChange={(v) => onResetDataChange(v === "reset")}
      >
        <Stack gap="xs" mt="xs">
          <Radio value="keep" label="残して起動" description="いまのデータを、起動するバージョンでそのまま開きます。" />
          <Radio
            value="reset"
            label="消して起動"
            description={`起動する直前に、${removedObjects}を消し、空の状態から起動します。元には戻せません。${keptRecords}は、この選択では消えません。`}
          />
        </Stack>
      </Radio.Group>
      {resetData ? null : risk === "older" ? (
        <Alert color="warning" title="データを書いたバージョンより古いバージョンで開きます">
          {details}
        </Alert>
      ) : (
        <>
          {details}
          {risk === "newer" ? (
            <Alert color="neutral" title="前のバージョンに戻せなくなることがあります">
              残したデータを新しいバージョンの {changed} で開くと、前のバージョンでは開けなくなることがあります。
              {resetToGoBack}
            </Alert>
          ) : risk === "either" ? (
            <Alert color="neutral" title="バージョンが変わると、データを開けないことがあります">
              データを書いたバージョンより古い {changed} で開くと、読めずに起動や処理に失敗することがあります。新しい{" "}
              {changed} で開くと、前のバージョンでは開けなくなることがあります。{resetToGoBack}
            </Alert>
          ) : null}
        </>
      )}
    </Part>
  );
}
