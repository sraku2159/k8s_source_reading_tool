import { Alert, Anchor, Button, Code, Group, Stack, Text } from "@mantine/core";
import { useState } from "react";
import type { OpenSourceResponse } from "../../gen/ui/v1/ui_pb";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { dirtyNote, shortCommit } from "./source";
import { sourceNotices } from "./sourceTrace";

/**
 * 開いたソースコードの見出し。パスと行、コンポーネントとコミット、その行の permalink を出し、作業ツリーに
 * コミットしていない変更があったときは、その知らせも出す。トレースから開いたときは、どのソースで開いたかを、最後のビルドと
 * 違うときと、分からないときに知らせる。
 */
export function SourceHeading({ component, page }: { component: string; page: OpenSourceResponse }) {
  return (
    <>
      <Group justify="space-between" align="flex-start" gap="xs">
        <Stack gap={2} style={{ minWidth: 0 }}>
          <Code fw={600} style={{ overflowWrap: "anywhere" }}>
            {page.path}:{Number(page.line)}
          </Code>
          <Text size="xs" c="dimmed">
            （{component}、コミット <Code title={page.commit}>{shortCommit(page.commit)}</Code>）
          </Text>
        </Stack>
        <PermalinkLine permalink={page.permalink} />
      </Group>
      {sourceNotices(component, page).map(({ text, warn }) => (
        <Alert key={text} color={warn ? "warning" : "neutral"} role="note">
          {text}
        </Alert>
      ))}
      {page.dirty ? (
        <Alert color="warning" role="note">
          {dirtyNote}
        </Alert>
      ) : null}
    </>
  );
}

/** その行の permalink を開くリンクと、コピーのボタン。permalink がなければその旨を出す。 */
function PermalinkLine({ permalink }: { permalink: string }) {
  const [copied, setCopied] = useState<string>();
  if (permalink === "") {
    return (
      <Text size="xs" c="dimmed">
        参照先に https のリモートがないので、permalink はありません。
      </Text>
    );
  }
  const copy = () => {
    const done = (message: string) => () => setCopied(message);
    const clipboard = typeof navigator === "undefined" ? undefined : navigator.clipboard;
    if (!clipboard) {
      setCopied("コピーできませんでした。リンクを開いて、アドレスをコピーしてください。");
      return;
    }
    clipboard
      .writeText(permalink)
      .then(
        done("permalink をコピーしました。"),
        done("コピーできませんでした。リンクを開いて、アドレスをコピーしてください。"),
      );
  };
  return (
    <Group gap="xs">
      <Anchor href={permalink} target="_blank" rel="noopener noreferrer" size="sm">
        permalink
      </Anchor>
      <Button leftSection={<Glyph icon={actionIcons.copy} />} variant="default" onClick={copy}>
        permalink をコピー
      </Button>
      {copied ? (
        <Text component="span" size="xs" role="status">
          {" "}
          {copied}
        </Text>
      ) : null}
    </Group>
  );
}
