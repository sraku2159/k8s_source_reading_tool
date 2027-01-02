import { Anchor, Box, Code, Divider, Stack, Table, Text } from "@mantine/core";
import { Fragment, type ReactNode } from "react";
import { docLinkTarget, isWebLink, splitByName, type Block, type Inline } from "./markdown";

/**
 * 公式ドキュメントのページの本文（parseMarkdown の結果）を描く。どれも文字として描き、HTML としては読まない。docs の中の
 * ページへのリンクは押すと onOpenDoc を呼び、外のサイト（http と https）へのリンクは新しいタブで開く。そのほかのリンクは
 * 文字だけにする。name（探した名前）が出てくるところは強調表示する。
 */
export function MarkdownView({
  blocks,
  name,
  onOpenDoc,
}: {
  blocks: Block[];
  name: string;
  onOpenDoc: (path: string, fragment: string) => void;
}) {
  return (
    <Stack gap="xs" style={{ overflowWrap: "anywhere" }}>
      {blocks.map((b, i) => (
        <BlockView key={i} block={b} name={name} onOpenDoc={onOpenDoc} />
      ))}
    </Stack>
  );
}

function BlockView({
  block,
  name,
  onOpenDoc,
}: {
  block: Block;
  name: string;
  onOpenDoc: (path: string, fragment: string) => void;
}) {
  const inline = (children: Inline[]) => <InlineView inlines={children} name={name} onOpenDoc={onOpenDoc} />;
  switch (block.type) {
    case "heading":
      return (
        <Text
          id={block.id || undefined}
          size={block.level <= 2 ? "md" : "sm"}
          fw={block.level <= 3 ? 700 : 600}
          mt="xs"
        >
          {inline(block.children)}
        </Text>
      );
    case "paragraph":
      return <Text size="sm">{inline(block.children)}</Text>;
    case "code":
      return (
        <Code
          block
          style={{ whiteSpace: "pre-wrap" }}
          aria-label={block.lang === "" ? "コード" : `${block.lang} のコード`}
        >
          {block.text}
        </Code>
      );
    case "quote":
      return (
        <Box pl="sm" style={{ borderLeft: "2px solid var(--mantine-color-default-border)" }}>
          <MarkdownView blocks={block.blocks} name={name} onOpenDoc={onOpenDoc} />
        </Box>
      );
    case "list":
      return (
        <Box component={block.ordered ? "ol" : "ul"} m={0} pl="lg">
          {block.items.map((item, i) => (
            <Box component="li" key={i} py={2}>
              <MarkdownView blocks={item} name={name} onOpenDoc={onOpenDoc} />
            </Box>
          ))}
        </Box>
      );
    case "table":
      return (
        <Table.ScrollContainer minWidth={0}>
          <Table fz="xs" withTableBorder={false}>
            <Table.Thead>
              <Table.Tr>
                {block.header.map((cell, i) => (
                  <Table.Th key={i}>{inline(cell)}</Table.Th>
                ))}
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {block.rows.map((row, i) => (
                <Table.Tr key={i}>
                  {row.map((cell, j) => (
                    <Table.Td key={j}>{inline(cell)}</Table.Td>
                  ))}
                </Table.Tr>
              ))}
            </Table.Tbody>
          </Table>
        </Table.ScrollContainer>
      );
    case "rule":
      return <Divider />;
  }
}

function InlineView({
  inlines,
  name,
  onOpenDoc,
}: {
  inlines: Inline[];
  name: string;
  onOpenDoc: (path: string, fragment: string) => void;
}): ReactNode {
  return inlines.map((node, i) => {
    switch (node.type) {
      case "text":
        return <Marked key={i} text={node.text} name={name} />;
      case "code":
        return (
          <Code key={i}>
            <Marked text={node.text} name={name} />
          </Code>
        );
      case "strong":
        return (
          <Text key={i} span fw={700} inherit>
            <InlineView inlines={node.children} name={name} onOpenDoc={onOpenDoc} />
          </Text>
        );
      case "em":
        return (
          <Text key={i} span fs="italic" inherit>
            <InlineView inlines={node.children} name={name} onOpenDoc={onOpenDoc} />
          </Text>
        );
      case "link": {
        const label = <InlineView inlines={node.children} name={name} onOpenDoc={onOpenDoc} />;
        const doc = docLinkTarget(node.href);
        if (doc) {
          return (
            <Anchor key={i} component="button" type="button" inherit onClick={() => onOpenDoc(doc.path, doc.fragment)}>
              {label}
            </Anchor>
          );
        }
        if (isWebLink(node.href)) {
          return (
            <Anchor key={i} href={node.href} target="_blank" rel="noopener noreferrer" inherit>
              {label}
            </Anchor>
          );
        }
        return <Fragment key={i}>{label}</Fragment>;
      }
    }
  });
}

/** name が出てくるところを強調表示した文字。 */
export function Marked({ text, name }: { text: string; name: string }) {
  return splitByName(text, name).map((part, i) =>
    part.match ? (
      <Box
        key={i}
        component="mark"
        data-name-match=""
        style={{ background: "var(--mantine-color-accent-light)", color: "inherit", borderRadius: 2 }}
      >
        {part.text}
      </Box>
    ) : (
      <Fragment key={i}>{part.text}</Fragment>
    ),
  );
}
