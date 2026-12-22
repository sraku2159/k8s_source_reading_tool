import { Badge, Code, Table, Text, UnstyledButton } from "@mantine/core";
import { featureInfo, featureStateInfo, type FeatureStatusLike } from "./features";

/** 一覧の1行。version は、一覧を決めた参照先（例: v1.36.0）。まだ選んでいなければ空。 */
export interface MatrixRow {
  component: string;
  version: string;
  features: readonly FeatureStatusLike[];
}

/**
 * コンポーネントごとに、機能を使えるかを並べた表。行のコンポーネントかバッジを押すと、onSelect で下の詳しい表を
 * そのコンポーネントに替える。
 */
export function FeatureMatrix({
  rows,
  selected,
  onSelect,
}: {
  rows: readonly MatrixRow[];
  selected: string;
  onSelect: (component: string) => void;
}) {
  const features = rows[0]?.features.map((f) => f.feature) ?? [];
  return (
    <Table.ScrollContainer minWidth={900}>
      <Table highlightOnHover aria-label="機能の一覧">
        <Table.Thead>
          <Table.Tr>
            <Table.Th>コンポーネント</Table.Th>
            {features.map((f) => (
              <Table.Th key={f}>{featureInfo(f).label}</Table.Th>
            ))}
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {rows.map((row) => (
            <Table.Tr
              key={row.component}
              bg={row.component === selected ? "var(--mantine-color-accent-light)" : undefined}
            >
              <Table.Th scope="row">
                <UnstyledButton
                  onClick={() => onSelect(row.component)}
                  aria-pressed={row.component === selected}
                  fz="sm"
                  fw={600}
                >
                  {row.component}
                </UnstyledButton>
                <Text size="xs" c="dimmed">
                  {row.version ? <Code fz="xs">{row.version}</Code> : "まだ起動していません"}
                </Text>
              </Table.Th>
              {row.features.map((f) => (
                <Table.Td key={f.feature}>
                  <StateBadge status={f} />
                </Table.Td>
              ))}
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
    </Table.ScrollContainer>
  );
}

/** 機能の状態のバッジ。 */
export function StateBadge({ status }: { status: FeatureStatusLike }) {
  const { label, color } = featureStateInfo(status);
  return (
    <Badge variant={status.state === "not-applicable" ? "outline" : "light"} color={color} size="sm" tt="none">
      {label}
    </Badge>
  );
}
