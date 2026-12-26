import { Button, Group, Paper, Stack, Text, Title } from "@mantine/core";
import type { ReactNode } from "react";
import type { Loadable } from "../../api/loadable";
import { EmptyState } from "../../ui/EmptyState";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { Loading } from "../../ui/Loading";
import { FeatureDetails } from "./FeatureDetails";
import { FeatureMatrix, type MatrixRow } from "./FeatureMatrix";
import { FailureAlert } from "../../ui/FailureAlert";

/** 詳しく出す行。component の行がなければ（URL の名前の間違いなど）、先頭の行。 */
export function selectedRow(rows: readonly MatrixRow[], component: string): MatrixRow | undefined {
  return rows.find((r) => r.component === component) ?? rows[0];
}

/** 一覧と、そこから詳しく出すコンポーネント。 */
interface ListProps {
  list: Loadable<{ rows: MatrixRow[] }>;
  component: string;
  onSelect: (component: string) => void;
}

/**
 * 使える機能の一覧のページの中身。上にコンポーネントごとの表、下に選んだコンポーネントの詳しい表を出し、最後に
 * children（外の定義）を置く。checking は、調べ直している途中か。
 */
export function FeaturesView({
  checking,
  onCheck,
  children,
  ...list
}: ListProps & { checking: boolean; onCheck: () => void; children?: ReactNode }) {
  return (
    <Stack component="section" gap="lg">
      <Group justify="space-between" align="flex-start">
        <Stack gap={4} flex="1 1 24rem">
          <Title order={1} size="h2">
            使える機能
          </Title>
          <Text size="sm" c="dimmed">
            選んだソース、ビルドしたバイナリ、動いているクラスタを調べて、コンポーネントごとに使える機能を出します。
            バイナリから調べるものは、ビルドするまで分かりません。
          </Text>
        </Stack>
        <Stack gap={4} align="flex-end">
          <Button
            size="xs"
            variant="default"
            leftSection={<Glyph icon={actionIcons.reload} />}
            loading={checking}
            onClick={onCheck}
          >
            調べ直す
          </Button>
          <Text size="xs" c="dimmed">
            調べるだけで、ビルドや起動はしません。
          </Text>
        </Stack>
      </Group>
      <FeatureList {...list} />
      {children}
    </Stack>
  );
}

function FeatureList({ list, component, onSelect }: ListProps) {
  switch (list.state) {
    case "loading":
      return <Loading>使える機能を調べています</Loading>;
    case "failed":
      return <FailureAlert failure={list.failure} />;
    case "loaded": {
      const row = selectedRow(list.rows, component);
      if (row === undefined) {
        return <EmptyState>調べるコンポーネントがありません。</EmptyState>;
      }
      return (
        <>
          <FeatureMatrix rows={list.rows} selected={row.component} onSelect={onSelect} />
          <Paper withBorder p="md" component="section" aria-label={`${row.component} の詳細`}>
            <Title order={2} size="h3" mb="xs">
              {row.component}
            </Title>
            <FeatureDetails component={row.component} features={row.features} />
          </Paper>
        </>
      );
    }
  }
}
