import { Anchor, Box, Button, Group, Paper, Stack, Text } from "@mantine/core";
import { useMemo, useState } from "react";
import { Link } from "react-router";
import type { FailureNotice } from "../../api/failure";
import { formatDateTime } from "../../api/timestamp";
import type { Goal, Note, NoteLink } from "../../gen/ui/v1/ui_pb";
import { FailureAlert } from "../../ui/FailureAlert";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { RemoveButton } from "../../ui/RemoveButton";
import { MarkdownView } from "../explain/MarkdownView";
import { NoteForm } from "./NoteForm";
import { linkView, noteBlocks, sameLink } from "./notes";
import type { NoteActions } from "./useNotes";

const ignoreDocLink = () => {};

/**
 * メモ1件。本文と付いている先を出し、本文を直す、消す。here は、いまこのメモを出している所（ゴールのページなど）で、付いている先の
 * 並びには出さず、そこから外すボタンを出す。外してもメモは残り、メモの一覧で見られる。
 */
export function NoteCard({
  note,
  here,
  goals,
  actions,
}: {
  note: Note;
  here?: NoteLink;
  goals: readonly Goal[] | undefined;
  actions: NoteActions;
}) {
  const [editing, setEditing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<FailureNotice>();
  const blocks = useMemo(() => noteBlocks(note.body), [note.body]);
  const run = (operation: Promise<FailureNotice | undefined>) => {
    setBusy(true);
    void operation.then((f) => {
      setBusy(false);
      setFailure(f);
    });
  };
  const links = here ? note.links.filter((l) => !sameLink(l, here)) : note.links;
  return (
    <Paper component="li" withBorder p="sm" radius="sm">
      <Stack gap="xs">
        {editing ? (
          <NoteForm
            label="メモを直す"
            body={note.body}
            onSave={(body) => actions.update(note, { body })}
            onDone={() => setEditing(false)}
          />
        ) : (
          <Box>
            <MarkdownView blocks={blocks} name="" onOpenDoc={ignoreDocLink} />
          </Box>
        )}
        <NoteLinks links={links} goals={goals} elsewhere={here !== undefined} />
        {editing ? null : (
          <Group gap="sm">
            <Button
              size="xs"
              variant="default"
              leftSection={<Glyph icon={actionIcons.edit} size="small" />}
              onClick={() => setEditing(true)}
            >
              直す
            </Button>
            {here ? (
              <Button
                size="xs"
                variant="default"
                leftSection={<Glyph icon={actionIcons.detach} size="small" />}
                title="メモは残り、メモの一覧で見られます"
                loading={busy}
                onClick={() => run(actions.update(note, { links }))}
              >
                ここから外す
              </Button>
            ) : (
              <RemoveButton
                confirm={
                  note.links.length > 1
                    ? `このメモは ${note.links.length} か所に付いています。消すと、どこからも見られなくなります。`
                    : "このメモを消します。元に戻せません。"
                }
                loading={busy}
                onRemove={() => run(actions.remove(note))}
              />
            )}
            <Text size="xs" c="dimmed">
              <time>{formatDateTime(note.updatedAt)}</time> に更新
            </Text>
          </Group>
        )}
        <FailureAlert failure={failure} />
      </Stack>
    </Paper>
  );
}

/** メモの付いている先。elsewhere は、いまいる所のほかの先だけを並べること。 */
function NoteLinks({
  links,
  goals,
  elsewhere,
}: {
  links: readonly NoteLink[];
  goals: readonly Goal[] | undefined;
  elsewhere: boolean;
}) {
  if (links.length === 0) {
    return elsewhere ? null : (
      <Text size="sm" c="dimmed">
        どこにも付いていません。
      </Text>
    );
  }
  return (
    <Group gap="xs" align="baseline">
      <Text size="sm" c="dimmed">
        {elsewhere ? "ほかに付いている先" : "付いている先"}
      </Text>
      <Group component="ul" gap="sm" m={0} p={0} style={{ listStyle: "none" }}>
        {links.map((l, i) => {
          const { text, to } = linkView(l, goals);
          return (
            <Text component="li" size="sm" key={i} style={{ overflowWrap: "anywhere" }}>
              {to ? (
                <Anchor component={Link} to={to} inherit>
                  {text}
                </Anchor>
              ) : (
                text
              )}
            </Text>
          );
        })}
      </Group>
    </Group>
  );
}
