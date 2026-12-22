import { Alert, Button, Group, Loader, Stack, Table, Text } from "@mantine/core";
import type { ReactNode } from "react";
import type { ComponentPreview, DataPreview } from "../../gen/ui/v1/ui_pb";
import { AppModal } from "../../ui/AppModal";
import { BuildSpaceNotice } from "../disk/BuildSpaceNotice";
import type { StartInput } from "./kubernetesVersion";
import type { LaunchChoice } from "./launchMode";
import { LaunchModePicker } from "./LaunchModePicker";
import { PlannedVersionSkew } from "./PlannedVersionSkew";
import { describeBuild, describeDataSource, describeVersions, opensOlder, summarizeStart } from "./startPreview";
import { useStartPreview } from "./useStartPreview";

/**
 * 起動の前の確認（docs/decisions/0036-dynamic-capabilities.md の「画面の流れ」の2、#842）。何をビルドし、何を起動し直し、
 * 残っているデータがどうなるか、ディスクの空きが足りるかを出し、起動オプションの渡し方を選ばせる。見込みを読めなくても、起動はできる。
 * input は起動のし方の入力、onLaunchChange は渡し方を選んだとき、onStart は起動を選んだとき。
 */
export function StartConfirmModal({
  opened,
  input,
  onLaunchChange,
  onStart,
  onClose,
}: {
  opened: boolean;
  input: StartInput;
  onLaunchChange: (choice: LaunchChoice) => void;
  onStart: () => void;
  onClose: () => void;
}) {
  const { version, pins = {}, launch, record } = input;
  return (
    <AppModal opened={opened} title="起動の前の確認" onClose={onClose}>
      <Preview input={input} />
      <BuildSpaceNotice />
      <PlannedVersionSkew version={version} pins={pins} />
      <LaunchModePicker pins={pins} chosen={launch} disabled={false} onChange={onLaunchChange} />
      {record ? <Text size="sm">起動を最初から記録します。記録は「トレース」の一覧に入ります。</Text> : null}
      <Group gap="xs" justify="flex-end">
        <Button variant="default" onClick={onClose}>
          起動しない
        </Button>
        <Button data-autofocus onClick={onStart}>
          この内容で起動
        </Button>
      </Group>
    </AppModal>
  );
}

function Preview({ input }: { input: StartInput }) {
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
          何が起きるかを調べられませんでした: {value.message}。このまま起動することはできます。
        </Alert>
      );
    case "loaded":
      return (
        <>
          <Builds components={value.preview.components} />
          <Data data={value.preview.data} />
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
  return (
    <Part title="ビルドと起動">
      <Text size="sm">
        {summary.build}
        {summary.process}
      </Text>
      <Table>
        <Table.Thead>
          <Table.Tr>
            <Table.Th>コンポーネント</Table.Th>
            <Table.Th>バージョン</Table.Th>
            <Table.Th>ビルド</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {components.map((c) => (
            <Table.Tr key={c.component}>
              <Table.Td>{c.component}</Table.Td>
              <Table.Td>{describeVersions(c)}</Table.Td>
              <Table.Td>{describeBuild(c)}</Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
    </Part>
  );
}

function Data({ data }: { data: readonly DataPreview[] }) {
  if (data.length === 0) {
    return (
      <Part title="残っているデータ">
        <Text size="sm">残っているデータはありません。空の状態から起動します。</Text>
      </Part>
    );
  }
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
                {d.component} には、どのバージョンが書いたかを記録していないデータもあります。
              </Text>,
            ]
          : []),
      ])}
    </Stack>
  );
  return (
    <Part title="残っているデータ">
      <Text size="sm">
        {data.map((d) => d.component).join("、")}{" "}
        のデータは消さずに、そのまま使います。消してから起動するときは、この確認を閉じ、「クラスタを停止」のあとに「データを初期化」を押してください。
      </Text>
      {opensOlder(data) ? (
        <Alert color="warning" title="データを書いたバージョンより古いバージョンで開きます">
          {details}
        </Alert>
      ) : (
        details
      )}
    </Part>
  );
}
