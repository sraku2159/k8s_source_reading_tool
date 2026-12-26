import { Alert, Checkbox, List, Paper, Stack, Text, Title } from "@mantine/core";
import type { DiskVersion } from "../../gen/ui/v1/ui_pb";
import { formatBytes } from "../../api/bytes";
import { RemoveButton } from "../../ui/RemoveButton";
import { diskVersionName } from "./disk";
import { planRemoval, removalKindNames, versionKey, type RemovalItem, type RemovalPlan } from "./removal";
import type { FailureNotice } from "../../api/failure";
import { FailureAlert } from "../../ui/FailureAlert";

/**
 * 選んだバージョンを消すと、何が消えて何が残るかの一覧と、消すボタン（docs/decisions/0036-dynamic-capabilities.md の
 * 「ディスク管理」の 3 と 4）。1つも選んでいないときも、何ができるかを出す。removing は、消している途中か。done は、消したあとの知らせ。
 */
export function RemovalPanel({
  versions,
  selected,
  withSource,
  removing,
  done,
  error,
  onWithSource,
  onRemove,
}: {
  versions: readonly DiskVersion[];
  selected: ReadonlySet<string>;
  withSource: boolean;
  removing: boolean;
  done?: string;
  error?: FailureNotice;
  onWithSource: (withSource: boolean) => void;
  onRemove: (plan: RemovalPlan) => void;
}) {
  const plan = planRemoval(versions, selected, withSource);
  const size = formatBytes(plan.bytes);
  return (
    <Paper withBorder p="sm" radius="sm" component="section" aria-label="消えるもの">
      <Stack gap="sm">
        <Title order={3} size="h4">
          消えるもの
        </Title>
        <Checkbox
          label="取り出したソースも消す"
          description="外すと、ビルドのキャッシュだけを消します。ソースも消すと、もう一度そのバージョンで起動するときに、取り出し直す分の時間がかかります。"
          checked={withSource}
          disabled={removing}
          onChange={(e) => onWithSource(e.currentTarget.checked)}
          maw={640}
        />
        {plan.items.length === 0 ? (
          <Text size="sm" c="dimmed">
            上の表でバージョンを選ぶと、消えるものがここに出ます。
          </Text>
        ) : (
          <List size="sm" aria-label="消えるものの一覧">
            {plan.items.map((i) => (
              <List.Item key={versionKey(i.version)}>
                <ItemText item={i} />
              </List.Item>
            ))}
          </List>
        )}
        <Text size="sm" c="dimmed">
          git の履歴、トレース、スナップショット、etcd
          のデータは消しません。過去のトレースのソースは、消したあとも開けます。
        </Text>
        {done ? (
          <Alert color="success" role="status">
            {done}
          </Alert>
        ) : null}
        <FailureAlert failure={error} />
        <RemoveButton
          // 選び直したら、確かめるところからやり直す。
          key={plan.removals.map((r) => `${r.kind} ${versionKey(r)}`).join()}
          disabled={plan.removals.length === 0}
          loading={removing}
          confirm={`上の一覧の ${plan.removals.length} 件を消します。約 ${size} 空きます。元に戻せません。`}
          onRemove={() => onRemove(plan)}
        />
      </Stack>
    </Paper>
  );
}

function ItemText({ item: { version, removal, bytes, note } }: { item: RemovalItem }) {
  return (
    <>
      {version.source} {diskVersionName(version)}:{" "}
      {removal ? `${removalKindNames[removal.kind]}（${formatBytes(bytes)}）` : "消えるものはありません"}
      {note ? (
        <Text size="xs" c="dimmed">
          {note}
        </Text>
      ) : null}
    </>
  );
}
