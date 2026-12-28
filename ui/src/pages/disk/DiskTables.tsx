import { Anchor, Badge, Checkbox, Code, Group, Stack, Table, Text, Title } from "@mantine/core";
import type { ReactNode } from "react";
import { Link } from "react-router";
import type { DiskEntry, DiskVersion } from "../../gen/ui/v1/ui_pb";
import { EmptyState } from "../../ui/EmptyState";
import { goalUrl } from "../goal/goals";
import { formatBytes } from "../../api/bytes";
import { shortCommit } from "../source/source";
import { formatDateTime } from "../../api/timestamp";
import { versionKey, whyKept } from "./removal";
import { diskKindInfo, diskVersionName, groupByKind, inUse } from "./disk";

function Section({ title, note, children }: { title: string; note: string; children: ReactNode }) {
  return (
    <Stack component="section" aria-label={title} gap="xs">
      <Title order={2} size="h3">
        {title}
      </Title>
      <Text size="sm" c="dimmed">
        {note}
      </Text>
      {children}
    </Stack>
  );
}

/**
 * バージョンごとの、取り出したソースとビルドのキャッシュの大きさと、使っているもの。componentsKnown が false なら、どの
 * コンポーネントが使っているかは分からない。selected は、消すために選んだもの（versionKey）。children は表の下に置く。
 */
export function DiskVersionsTable({
  versions,
  componentsKnown,
  selected,
  onSelect,
  children,
}: {
  versions: readonly DiskVersion[];
  componentsKnown: boolean;
  selected: ReadonlySet<string>;
  onSelect: (version: DiskVersion, selected: boolean) => void;
  children?: ReactNode;
}) {
  return (
    <Section
      title="バージョンごと"
      note="最後に使った新しいものから並べています。ビルドのキャッシュは、そのバージョンをもう一度ビルドすれば作り直されます。"
    >
      {versions.length === 0 ? (
        <EmptyState>取り出したソースはまだありません。クラスタを起動すると、ここに出ます。</EmptyState>
      ) : (
        <Table.ScrollContainer minWidth={820}>
          <Table aria-label="バージョンごとの使用量">
            <Table.Thead>
              <Table.Tr>
                <Table.Th>消す</Table.Th>
                <Table.Th>バージョン</Table.Th>
                <Table.Th ta="right">ソース</Table.Th>
                <Table.Th ta="right">ビルドのキャッシュ</Table.Th>
                <Table.Th ta="right">合計</Table.Th>
                <Table.Th>最後に使った時刻</Table.Th>
                <Table.Th>使っているもの</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {versions.map((v) => (
                <VersionRow
                  key={versionKey(v)}
                  version={v}
                  componentsKnown={componentsKnown}
                  selected={selected.has(versionKey(v))}
                  onSelect={(s) => onSelect(v, s)}
                />
              ))}
            </Table.Tbody>
          </Table>
        </Table.ScrollContainer>
      )}
      {versions.length === 0 ? null : children}
    </Section>
  );
}

function VersionRow({
  version: v,
  componentsKnown,
  selected,
  onSelect,
}: {
  version: DiskVersion;
  componentsKnown: boolean;
  selected: boolean;
  onSelect: (selected: boolean) => void;
}) {
  const kept = whyKept(v.keep);
  return (
    <Table.Tr>
      <Table.Td>
        <Checkbox
          aria-label={`${v.source} ${diskVersionName(v)} を消す`}
          checked={selected && kept === undefined}
          disabled={kept !== undefined}
          onChange={(e) => onSelect(e.currentTarget.checked)}
        />
      </Table.Td>
      <Table.Th scope="row">
        <Text size="sm" fw={600}>
          {v.source} {diskVersionName(v)}
        </Text>
        {v.tags.length > 0 ? <Code fz="xs">{shortCommit(v.commit)}</Code> : null}
      </Table.Th>
      <Table.Td ta="right">{formatBytes(v.sourceBytes)}</Table.Td>
      <Table.Td ta="right">{formatBytes(v.cacheBytes)}</Table.Td>
      <Table.Td ta="right" fw={600}>
        {formatBytes(v.sourceBytes + v.cacheBytes)}
      </Table.Td>
      <Table.Td>
        <time>{formatDateTime(v.usedAt)}</time>
      </Table.Td>
      <Table.Td>
        <Users version={v} known={componentsKnown && v.keep !== "unreadable"} />
        {kept ? (
          <Text size="xs" c="dimmed">
            {kept}
          </Text>
        ) : null}
      </Table.Td>
    </Table.Tr>
  );
}

/**
 * バージョンを使っているコンポーネントと、そのバージョンで記録したトレースを結んだゴール。known は、使っているものをすべて調べられた
 * こと（動いているコンポーネントのバージョンが分かり、ゴールとトレースをすべて読めた）。
 */
function Users({ version: v, known }: { version: DiskVersion; known: boolean }) {
  if (!inUse(v)) {
    return (
      <Text size="sm" c="dimmed">
        {known ? "使っていません" : "分かりません"}
      </Text>
    );
  }
  return (
    <Stack gap={4}>
      {v.components.length > 0 ? (
        <Group gap={4}>
          {v.components.map((c) => (
            <Badge key={c} size="sm" variant="light" tt="none">
              {c}
            </Badge>
          ))}
        </Group>
      ) : null}
      {v.goals.map((g) => (
        <Text key={g.id} size="sm">
          ゴール「
          <Anchor component={Link} to={goalUrl(g.id)} viewTransition inherit>
            {g.title}
          </Anchor>
          」のトレース
        </Text>
      ))}
    </Stack>
  );
}

/** バージョンで分かれないものを、種類ごとにまとめた表。 */
export function DiskOthersTable({ entries }: { entries: readonly DiskEntry[] }) {
  return (
    <Section title="そのほか" note="いくつかのバージョンで一緒に使うものと、記録したもの。">
      <Table.ScrollContainer minWidth={640}>
        <Table aria-label="そのほかの使用量">
          <Table.Thead>
            <Table.Tr>
              <Table.Th>種類</Table.Th>
              <Table.Th>内訳</Table.Th>
              <Table.Th ta="right">合計</Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {groupByKind(entries).map((row) => (
              <Table.Tr key={row.kind}>
                <Table.Th scope="row">
                  <Text size="sm" fw={600}>
                    {diskKindInfo(row.kind).label}
                  </Text>
                  <Text size="xs" c="dimmed" fw={400}>
                    {diskKindInfo(row.kind).description}
                  </Text>
                </Table.Th>
                <Table.Td>
                  {row.items
                    .filter((i) => i.name !== "")
                    .map((i) => (
                      <Text key={i.name} size="sm">
                        {i.name}: {formatBytes(i.bytes)}
                      </Text>
                    ))}
                </Table.Td>
                <Table.Td ta="right" fw={600}>
                  {formatBytes(row.bytes)}
                </Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </Table>
      </Table.ScrollContainer>
    </Section>
  );
}
