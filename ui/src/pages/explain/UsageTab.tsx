import { Anchor, Badge, Box, Button, Group, Stack, Text, UnstyledButton } from "@mantine/core";
import { useEffect, useMemo, useRef, useState } from "react";
import { EmptyState } from "../../ui/EmptyState";
import { Loading } from "../../ui/Loading";
import type { PendingLookup } from "./explain";
import { parseMarkdown } from "./markdown";
import { Marked, MarkdownView } from "./MarkdownView";
import {
  countLabel,
  docsPlace,
  remainingLabel,
  usageDescription,
  usagePageStep,
  type DocPageAnswer,
  type UsageAnswer,
  type UsageQuery,
} from "./usage";
import { useNameLookup } from "./useNameLookup";
import { FailureAlert } from "../../ui/FailureAlert";

/** 開いているページ。fragment は、リンクの #見出し（空なら名前が最初に出てくるところへ動く）。 */
interface OpenedPage {
  path: string;
  fragment: string;
}

/** 使い方のタブ。名前が出てくる公式ドキュメントのページを並べ、押したページの本文をタブの中で読む。 */
export function UsageTab({ query }: { query: UsageQuery }) {
  const lookup = useNameLookup<UsageAnswer, { state: "found"; answer: UsageAnswer }>(
    query.key,
    query.component,
    query.find,
    (answer) => ({ state: "found", answer }),
    "公式ドキュメントのページの取得",
  );
  const [history, setHistory] = useState<{ key: string; pages: OpenedPage[] }>({ key: query.key, pages: [] });
  const opened = history.key === query.key ? history.pages : [];
  const setOpened = (pages: OpenedPage[]) => setHistory({ key: query.key, pages });
  switch (lookup.state) {
    case "unavailable":
      return <EmptyState kind="reason">公式ドキュメントのページはまだ調べられません。</EmptyState>;
    case "loading":
      return (
        <Loading>
          公式ドキュメントから、名前が出てくるページを探しています（初めてのときは docs を取ってきます）
        </Loading>
      );
    case "notBuilt":
      return (
        <EmptyState kind="reason">
          {lookup.component} をビルドすると、そのバージョンに合った公式ドキュメントのページを探せます。
        </EmptyState>
      );
    case "failed":
      return <FailureAlert failure={lookup.failure} />;
    case "found": {
      const { answer } = lookup;
      const current = opened.at(-1);
      if (current) {
        return (
          <DocReader
            key={`${current.path}#${current.fragment}`}
            query={query}
            version={answer.source?.version ?? ""}
            name={answer.name}
            page={current}
            canGoBack={opened.length > 1}
            onBack={() => setOpened(opened.slice(0, -1))}
            onList={() => setOpened([])}
            onOpenDoc={(path, fragment) => setOpened([...opened, { path, fragment }])}
          />
        );
      }
      return (
        <UsageList component={query.component} answer={answer} onOpen={(path) => setOpened([{ path, fragment: "" }])} />
      );
    }
  }
}

/** 名前が出てくるページの一覧。usagePageStep ずつ出す。 */
function UsageList({
  component,
  answer,
  onOpen,
}: {
  component: string;
  answer: UsageAnswer;
  onOpen: (path: string) => void;
}) {
  const [shown, setShown] = useState(usagePageStep);
  const pages = answer.pages.slice(0, shown);
  return (
    <Stack gap="xs">
      <Text size="xs" c="dimmed">
        {usageDescription(component, answer.name, answer.source)}
        {answer.pages.length > 0 ? ` ${answer.pages.length} ページあります。` : ""}
      </Text>
      {answer.pages.length === 0 ? (
        <EmptyState kind="reason">公式ドキュメントに {answer.name} が出てくるページは見つかりませんでした。</EmptyState>
      ) : (
        <Box component="ul" m={0} p={0} style={{ listStyle: "none" }}>
          {pages.map((p) => (
            <Box
              component="li"
              key={p.path}
              py={6}
              style={{ borderTop: "1px solid var(--mantine-color-default-border)" }}
            >
              <UnstyledButton onClick={() => onOpen(p.path)} aria-label={`${p.title} を開く`} w="100%">
                <Group gap={6} wrap="nowrap" align="baseline">
                  <Text size="sm" fw={600} c="accent">
                    {p.title}
                  </Text>
                  {p.primary ? (
                    <Badge size="xs" variant="light" color="accent">
                      {answer.name} の説明のページ
                    </Badge>
                  ) : null}
                </Group>
                <Text size="xs" c="dimmed" ff="monospace" style={{ overflowWrap: "anywhere" }}>
                  {docsPlace(p.path)}・{countLabel(p)}
                </Text>
                {p.snippet === "" ? null : (
                  <Text size="xs" c="dimmed" mt={2} style={{ overflowWrap: "anywhere" }}>
                    <Marked text={p.snippet} name={answer.name} />
                  </Text>
                )}
              </UnstyledButton>
            </Box>
          ))}
        </Box>
      )}
      {shown < answer.pages.length ? (
        <Button variant="subtle" size="xs" onClick={() => setShown(shown + usagePageStep)}>
          {remainingLabel(shown, answer.pages.length)}
        </Button>
      ) : null}
    </Stack>
  );
}

/** 1つのページの本文。開いたら、リンクの見出しか、名前が最初に出てくるところへ動く。 */
function DocReader({
  query,
  version,
  name,
  page,
  canGoBack,
  onBack,
  onList,
  onOpenDoc,
}: {
  query: UsageQuery;
  version: string;
  name: string;
  page: OpenedPage;
  canGoBack: boolean;
  onBack: () => void;
  onList: () => void;
  onOpenDoc: (path: string, fragment: string) => void;
}) {
  const lookup = useNameLookup<DocPageAnswer, { state: "found"; page: DocPageAnswer } | PendingLookup>(
    `${version}/${page.path}`,
    query.component,
    (signal) => query.open(version, page.path, signal),
    (res) => ({ state: "found", page: res }),
    "ページの本文の取得",
  );
  const found = lookup.state === "found" ? lookup.page : undefined;
  const blocks = useMemo(() => (found ? parseMarkdown(found.markdown) : []), [found]);
  const body = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!found || !body.current) {
      return;
    }
    const target =
      (page.fragment !== "" ? body.current.querySelector(`[id="${CSS.escape(page.fragment)}"]`) : null) ??
      body.current.querySelector("[data-name-match]");
    target?.scrollIntoView?.({ block: "center" });
  }, [found, page.fragment]);
  return (
    <Stack gap="xs">
      <Group gap="xs">
        <Button variant="subtle" size="xs" onClick={onList}>
          一覧に戻る
        </Button>
        {canGoBack ? (
          <Button variant="subtle" size="xs" onClick={onBack}>
            前に開いたページに戻る
          </Button>
        ) : null}
      </Group>
      <DocReaderBody lookup={lookup} name={name} path={page.path} />
      {found ? (
        <div ref={body}>
          <MarkdownView blocks={blocks} name={name} onOpenDoc={onOpenDoc} />
        </div>
      ) : null}
    </Stack>
  );
}

/** ページの題名と、どこのページかの説明。読み込み中と失敗も出す。 */
function DocReaderBody({
  lookup,
  name,
  path,
}: {
  lookup: { state: "found"; page: DocPageAnswer } | PendingLookup;
  name: string;
  path: string;
}) {
  switch (lookup.state) {
    case "unavailable":
    case "loading":
      return <Loading>{docsPlace(path)} を読み込んでいます</Loading>;
    case "notBuilt":
      return <EmptyState kind="reason">{docsPlace(path)} は、このバージョンの docs にありません。</EmptyState>;
    case "failed":
      return <FailureAlert failure={lookup.failure} />;
    case "found":
      return (
        <Stack gap={2}>
          <Text size="md" fw={700}>
            {lookup.page.title}
          </Text>
          <Text size="xs" c="dimmed" style={{ overflowWrap: "anywhere" }}>
            kubernetes/website の {lookup.page.source?.branch} ブランチにある {docsPlace(lookup.page.path)} です。本文の{" "}
            {name} を強調表示しています。docs
            の中のリンクはこのパネルの中で、外のサイトへのリンクは新しいタブで開きます。
            {lookup.page.link !== "" ? (
              <>
                {" "}
                <Anchor href={lookup.page.link} target="_blank" rel="noopener noreferrer" inherit>
                  GitHub でこのファイルを開く
                </Anchor>
              </>
            ) : null}
          </Text>
        </Stack>
      );
  }
}
