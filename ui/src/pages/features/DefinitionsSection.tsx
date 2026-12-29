import { Alert, Badge, Button, Code, Group, List, Stack, Table, Text, Title } from "@mantine/core";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { formatDateTime } from "../../api/timestamp";
import { ActionError } from "../../ui/ActionError";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { definitionErrorPlace, type DefinitionErrorLike } from "./features";
import type { FailureNotice } from "../../api/failure";

/** 1つの種類の外の定義（api/ui/v1 の DefinitionKindReport）。 */
export interface DefinitionKindLike {
  kind: string;
  files: readonly { path: string; sha256: string }[];
  replaced: readonly string[];
  added: readonly string[];
  errors: readonly DefinitionErrorLike[];
}

/** 外の定義のディレクトリを読んだ結果（api/ui/v1 の DefinitionReport）。 */
export interface DefinitionReportLike {
  dir: string;
  kinds: readonly DefinitionKindLike[];
  unused: readonly DefinitionErrorLike[];
}

/**
 * 外から渡した定義の一覧とエラー、読み直すボタン。reloading は、読み直している途中か。reloaded は、最後に読み直した時刻と、前と
 * 何が変わったか。
 */
export function DefinitionsSection({
  report,
  reloading,
  error,
  reloaded,
  onReload,
}: {
  report: DefinitionReportLike;
  reloading: boolean;
  error?: FailureNotice;
  reloaded?: { at: Date; text: string };
  onReload: () => void;
}) {
  const errors = report.kinds.flatMap((k) => k.errors);
  return (
    <Stack component="section" aria-label="外の定義" gap="sm">
      <Group justify="space-between" align="flex-start">
        <Stack gap={4}>
          <Title order={2} size="h3">
            外の定義
          </Title>
          <Text size="sm" c="dimmed">
            バージョンごとの違いは、このツールのデフォルトの定義で決めています。
            <Code>kaidoku-dev up -definitions &lt;ディレクトリ&gt;</Code> で渡したファイルで、置き換えられます。
          </Text>
        </Stack>
        <Stack gap={4} align="flex-end">
          <Button
            size="xs"
            variant="default"
            leftSection={<Glyph icon={actionIcons.reload} />}
            disabled={report.dir === ""}
            loading={reloading}
            onClick={onReload}
          >
            定義を読み直す
          </Button>
          <Text size="xs" c="dimmed">
            {report.dir === ""
              ? "渡したディレクトリがないので、読み直すものがありません。"
              : "渡したディレクトリのファイルをすべて読み直します。動いているコンポーネントには、次の起動から反映されます。"}
          </Text>
        </Stack>
      </Group>
      <ActionError failure={error} />
      {reloaded ? (
        <Text size="sm" role="status" style={{ overflowWrap: "anywhere" }}>
          <time>{formatDateTime(timestampFromDate(reloaded.at))}</time> に定義を読み直しました。{reloaded.text}
        </Text>
      ) : null}
      {errors.length > 0 ? (
        <Alert color="danger" title="エラーのある種類は、デフォルトの定義を使っています">
          <Text size="sm">
            次のファイルを読めないか、中身が正しくありません。直してから「定義を読み直す」を押すと使います。
          </Text>
          <DefinitionErrors errors={errors} />
        </Alert>
      ) : null}
      {report.unused.length > 0 ? (
        <Alert color="warning" title="どの種類にも当たらないので、使っていないもの">
          <Text size="sm">
            定義のファイルは、種類の名前のディレクトリ（例: <Code>sources/</Code>
            ）の直下に置くと読みます。種類の名前は、下の表にあります。
          </Text>
          <DefinitionErrors errors={report.unused} />
        </Alert>
      ) : null}
      <Table aria-label="定義の種類">
        <Table.Thead>
          <Table.Tr>
            <Table.Th>種類</Table.Th>
            <Table.Th>使っている定義</Table.Th>
            <Table.Th>読んだファイル</Table.Th>
            <Table.Th>置き換えた・足した定義</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {report.kinds.map((k) => (
            <KindRow key={k.kind} kind={k} />
          ))}
        </Table.Tbody>
      </Table>
    </Stack>
  );
}

function DefinitionErrors({ errors }: { errors: readonly DefinitionErrorLike[] }) {
  return (
    <List size="sm">
      {errors.map((e) => (
        <List.Item key={`${definitionErrorPlace(e)} ${e.reason}`} style={{ overflowWrap: "anywhere" }}>
          <Code>{definitionErrorPlace(e)}</Code>
          <ErrorDetail text={e.reason} />
        </List.Item>
      ))}
    </List>
  );
}

/** 種類の、いま使っている定義の表示。 */
function usedDefinitions(kind: DefinitionKindLike) {
  if (kind.errors.length > 0) {
    return { label: "デフォルト（外の定義にエラー）", color: "danger" as const };
  }
  return kind.files.length > 0
    ? { label: "デフォルトを外の定義で変えたもの", color: "info" as const }
    : { label: "デフォルト", color: "neutral" as const };
}

function KindRow({ kind }: { kind: DefinitionKindLike }) {
  const used = usedDefinitions(kind);
  const changes = [...kind.replaced.map((id) => `${id}（置き換え）`), ...kind.added.map((id) => `${id}（追加）`)];
  return (
    <Table.Tr style={{ verticalAlign: "top" }}>
      <Table.Th scope="row">
        <Code>{kind.kind}</Code>
      </Table.Th>
      <Table.Td>
        <Badge variant="light" color={used.color} size="sm" tt="none">
          {used.label}
        </Badge>
      </Table.Td>
      <Table.Td>
        {kind.files.length === 0 ? (
          <Text size="sm" c="dimmed">
            なし
          </Text>
        ) : (
          kind.files.map((f) => (
            <Text key={f.path} size="sm">
              {f.path}{" "}
              <Text component="span" size="xs" c="dimmed" ff="monospace" title={`sha256: ${f.sha256}`}>
                sha256:{f.sha256.slice(0, 12)}
              </Text>
            </Text>
          ))
        )}
      </Table.Td>
      <Table.Td>
        <Text size="sm" c={changes.length === 0 ? "dimmed" : undefined}>
          {changes.length === 0 ? "なし" : changes.join("、")}
        </Text>
      </Table.Td>
    </Table.Tr>
  );
}
