import { Anchor, Badge, Box, Group, Stack, Tabs, Text } from "@mantine/core";
import { useState, type ReactNode } from "react";
import { Link } from "react-router";
import { EmptyState } from "../../ui/EmptyState";
import { ExpandToggle } from "../values/ExpandToggle";
import type { JsonSchema } from "../submit/schema";
import {
  definitionUrl,
  explainTabLabels,
  explainTabs,
  fieldEntries,
  type DefinitionLookup,
  type ExplainTab,
  type FieldEntry,
} from "./explain";

/**
 * 説明パネル（docs/decisions/0023-goal-driven-reading.md の「3. 説明パネル」）。YAML の kind、feature gate、起動オプションの
 * 説明を、概要、定義、フィールドのタブで出す。overview は概要のタブの中身。fields（フィールドの木）を渡したときだけ
 * フィールドのタブを出す。label は、タブの一覧の名前（何の説明か）。
 */
export function ExplainPanel({
  label,
  overview,
  definition,
  fields,
}: {
  label: string;
  overview: ReactNode;
  definition: DefinitionLookup;
  fields?: JsonSchema;
}) {
  const tabs = explainTabs(fields !== undefined);
  const [tab, setTab] = useState<ExplainTab>("overview");
  return (
    <Tabs value={tab} onChange={(v) => setTab(tabs.find((t) => t === v) ?? "overview")} keepMounted={false}>
      <Tabs.List aria-label={label}>
        {tabs.map((t) => (
          <Tabs.Tab key={t} value={t}>
            {explainTabLabels[t]}
          </Tabs.Tab>
        ))}
      </Tabs.List>
      <Tabs.Panel value="overview" pt="sm">
        <Stack gap="sm">{overview}</Stack>
      </Tabs.Panel>
      <Tabs.Panel value="definition" pt="sm">
        <DefinitionTab definition={definition} />
      </Tabs.Panel>
      {fields ? (
        <Tabs.Panel value="fields" pt="sm">
          <FieldTree schema={fields} />
        </Tabs.Panel>
      ) : null}
    </Tabs>
  );
}

function DefinitionTab({ definition }: { definition: DefinitionLookup }) {
  if (definition.state === "unavailable") {
    return <EmptyState kind="reason">定義の場所はまだ調べられません。</EmptyState>;
  }
  return (
    <Stack gap={4}>
      <Text size="sm" ff="monospace" style={{ overflowWrap: "anywhere" }}>
        {definition.path}:{definition.line}
      </Text>
      <Anchor component={Link} to={definitionUrl(definition)} size="sm">
        ソースコードで開く
      </Anchor>
    </Stack>
  );
}

/** フィールドの木。名前、型、必須かどうか、説明を並べ、子のあるフィールドは開いて子を見る。 */
function FieldTree({ schema }: { schema: JsonSchema }) {
  const entries = fieldEntries(schema);
  if (entries.length === 0) {
    return <EmptyState kind="reason">この種類にはフィールドの情報がありません。</EmptyState>;
  }
  return <FieldList entries={entries} />;
}

function FieldList({ entries }: { entries: FieldEntry[] }) {
  return (
    <Box component="ul" m={0} p={0} style={{ listStyle: "none" }}>
      {entries.map((e) => (
        <FieldItem key={e.path} entry={e} />
      ))}
    </Box>
  );
}

function FieldItem({ entry }: { entry: FieldEntry }) {
  const [open, setOpen] = useState(false);
  const hasChildren = entry.children.length > 0;
  return (
    <Box component="li" py={4} aria-label={entry.path}>
      <Group gap={6} wrap="nowrap" align="center">
        {hasChildren ? (
          <ExpandToggle open={open} label={`${entry.path} の子のフィールド`} onToggle={() => setOpen((o) => !o)} />
        ) : (
          <Box w={22} />
        )}
        <Text size="sm" ff="monospace" fw={600}>
          {entry.name}
        </Text>
        {entry.type === "" ? null : (
          <Text size="xs" ff="monospace" c="dimmed">
            {entry.type}
          </Text>
        )}
        {entry.required ? (
          <Badge size="xs" variant="light" color="warning">
            必須
          </Badge>
        ) : null}
      </Group>
      {entry.description === "" ? null : (
        <Text size="xs" c="dimmed" pl={28} style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
          {entry.description}
        </Text>
      )}
      {open && hasChildren ? (
        <Box pl="md">
          <FieldList entries={entry.children} />
        </Box>
      ) : null}
    </Box>
  );
}
