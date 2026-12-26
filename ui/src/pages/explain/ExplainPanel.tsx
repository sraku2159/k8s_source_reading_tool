import { Anchor, Badge, Box, Group, Stack, Tabs, Text } from "@mantine/core";
import { useState, type ReactNode } from "react";
import { Link } from "react-router";
import { EmptyState } from "../../ui/EmptyState";
import { Loading } from "../../ui/Loading";
import { ExpandToggle } from "../values/ExpandToggle";
import type { JsonSchema } from "../submit/schema";
import {
  definitionUrl,
  explainTabLabels,
  explainTabs,
  fieldEntries,
  relatedDescription,
  relatedNotSearched,
  type DefinitionLink,
  type DefinitionLookup,
  type ExplainTab,
  type FieldEntry,
  type ReferenceGroup,
  type RelatedSubject,
} from "./explain";
import { useReferences, type ReferencesAnswer } from "./useReferences";
import type { UsageQuery } from "./usage";
import { UsageTab } from "./UsageTab";
import { FailureAlert } from "../../ui/FailureAlert";

/**
 * 関連のタブで調べること。key が変わると調べ直す。component は、まだビルドしていないときに出すコンポーネントの名前。
 * find は FindNameReferences を呼ぶ。関連のタブを開いたときに初めて調べる。
 */
export interface RelatedQuery {
  key: string;
  component: string;
  subject: RelatedSubject;
  find: (signal: AbortSignal) => Promise<ReferencesAnswer>;
}

/**
 * 説明パネル（docs/decisions/0023-goal-driven-reading.md の「3. 説明パネル」）。YAML の kind、feature gate、起動オプションの
 * 説明を、概要、定義、フィールド、関連、使い方のタブで出す。overview は概要のタブの中身。fields（フィールドのツリー）を渡した
 * ときだけフィールドのタブを出す。related は関連のタブ、usage は使い方のタブで調べること。label は、タブの一覧の名前
 * （何の説明か）。
 */
export function ExplainPanel({
  label,
  overview,
  definition,
  fields,
  related,
  usage,
}: {
  label: string;
  overview: ReactNode;
  definition: DefinitionLookup;
  fields?: JsonSchema;
  related: RelatedQuery;
  usage: UsageQuery;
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
      <Tabs.Panel value="related" pt="sm">
        <RelatedTab query={related} />
      </Tabs.Panel>
      <Tabs.Panel value="usage" pt="sm">
        <UsageTab query={usage} />
      </Tabs.Panel>
    </Tabs>
  );
}

/** 関連のタブ。開いたときに使っている箇所を調べる（keepMounted が false なので、開くまで作らない）。 */
function RelatedTab({ query }: { query: RelatedQuery }) {
  const lookup = useReferences(query.key, query.component, query.find);
  switch (lookup.state) {
    case "unavailable":
      return <EmptyState kind="reason">使っている箇所はまだ調べられません。</EmptyState>;
    case "loading":
      return <Loading>使っている箇所を調べています</Loading>;
    case "notBuilt":
      return (
        <EmptyState kind="reason">
          {lookup.component} をビルドすると、参照先のソースで使っている箇所を調べられます。
        </EmptyState>
      );
    case "failed":
      return <FailureAlert failure={lookup.failure} />;
    case "found":
      if (!lookup.searched) {
        return <EmptyState kind="reason">{relatedNotSearched(query.subject)}</EmptyState>;
      }
      return <ReferenceGroups component={lookup.component} subject={query.subject} groups={lookup.groups} />;
  }
}

/** ディレクトリごとの、使っている箇所。押すと、そのコンポーネントのソースコードのページで開く。 */
function ReferenceGroups({
  component,
  subject,
  groups,
}: {
  component: string;
  subject: RelatedSubject;
  groups: ReferenceGroup[];
}) {
  const count = groups.reduce((n, g) => n + g.items.length, 0);
  return (
    <Stack gap="xs">
      <Text size="xs" c="dimmed">
        {relatedDescription(subject, component)}
        {count > 0 ? ` ${groups.length} 個のディレクトリに、合わせて ${count} 件あります。` : ""}
      </Text>
      {count === 0 ? (
        <EmptyState kind="reason">参照先のソースに使っている箇所が見つかりませんでした。</EmptyState>
      ) : (
        groups.map((g) => (
          <Box key={g.dir} component="section" aria-label={g.dir}>
            <Text size="xs" ff="monospace" fw={500} style={{ overflowWrap: "anywhere" }}>
              {g.dir}
            </Text>
            <Box component="ul" m={0} p={0} pl="sm" style={{ listStyle: "none" }}>
              {g.items.map((item) => (
                <Box component="li" key={`${item.path}:${item.line}`} py={2}>
                  <Anchor
                    component={Link}
                    to={definitionUrl(component, item)}
                    size="sm"
                    style={{ overflowWrap: "anywhere" }}
                  >
                    <Text span size="sm" ff="monospace">
                      {item.function === "" ? "関数の外" : item.function}
                    </Text>{" "}
                    <Text span size="xs" c="dimmed" ff="monospace">
                      {fileName(item.path)}:{item.line}
                    </Text>
                  </Anchor>
                </Box>
              ))}
            </Box>
          </Box>
        ))
      )}
    </Stack>
  );
}

/** パスの最後の名前（ファイル名）。 */
function fileName(path: string): string {
  return path.slice(path.lastIndexOf("/") + 1);
}

function DefinitionTab({ definition }: { definition: DefinitionLookup }) {
  switch (definition.state) {
    case "unavailable":
      return <EmptyState kind="reason">定義の場所はまだ調べられません。</EmptyState>;
    case "loading":
      return <Loading>定義の場所を調べています</Loading>;
    case "notBuilt":
      return (
        <EmptyState kind="reason">
          {definition.component} をビルドすると、参照先のソースで定義の場所を調べられます。
        </EmptyState>
      );
    case "failed":
      return <FailureAlert failure={definition.failure} />;
    case "found":
      return <DefinitionLinks component={definition.component} links={definition.links} />;
  }
}

/** 定義の位置の候補。押すと、そのコンポーネントのソースコードのページで開く。 */
function DefinitionLinks({ component, links }: { component: string; links: DefinitionLink[] }) {
  if (links.length === 0) {
    return <EmptyState kind="reason">参照先のソースに定義が見つかりませんでした。</EmptyState>;
  }
  return (
    <Stack gap="xs">
      <Text size="xs" c="dimmed">
        {component}{" "}
        を最後にビルドしたときの参照先のソースで、定義した箇所を探した結果です。押すと、そのファイルをソースコードのページで開きます。
        {links.length > 1 ? ` 候補が ${links.length} 件あります。確からしい順に並べています。` : ""}
      </Text>
      <Box component="ul" m={0} p={0} style={{ listStyle: "none" }}>
        {links.map((l) => (
          <Box component="li" key={`${l.path}:${l.line}`} py={2}>
            <Anchor
              component={Link}
              to={definitionUrl(component, l)}
              size="sm"
              ff="monospace"
              style={{ overflowWrap: "anywhere" }}
            >
              {l.path}:{l.line}
            </Anchor>
          </Box>
        ))}
      </Box>
    </Stack>
  );
}

/** フィールドのツリー。名前、型、必須かどうか、説明を並べ、子のあるフィールドは開いて子を見る。 */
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
