import { Button, Stack } from "@mantine/core";
import { useState } from "react";
import type { Goal, Note, NoteLink } from "../../gen/ui/v1/ui_pb";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { NoteCard } from "./NoteCard";
import { NoteForm } from "./NoteForm";
import { notesAt } from "./notes";
import type { NoteActions } from "./useNotes";

/** link に付いているメモの並びと、そこに新しいメモを書く入力。name は、付ける所の名前（例: このゴール）。 */
export function LinkedNotes({
  link,
  name,
  notes,
  goals,
  actions,
}: {
  link: NoteLink;
  name: string;
  notes: readonly Note[];
  goals: readonly Goal[] | undefined;
  actions: NoteActions;
}) {
  const [writing, setWriting] = useState(false);
  const here = notesAt(notes, link);
  return (
    <Stack gap="xs">
      {here.length > 0 ? (
        <Stack component="ul" aria-label={`${name}のメモ`} gap="xs" m={0} p={0} style={{ listStyle: "none" }}>
          {here.map((n) => (
            <NoteCard key={n.id} note={n} here={link} goals={goals} actions={actions} />
          ))}
        </Stack>
      ) : null}
      {writing ? (
        <NoteForm
          label={`${name}に付けるメモ`}
          onSave={(body) => actions.create(body, [link])}
          onDone={() => setWriting(false)}
        />
      ) : (
        <Button
          size="xs"
          variant="default"
          leftSection={<Glyph icon={actionIcons.add} size="small" />}
          aria-label={`${name}にメモを書く`}
          style={{ alignSelf: "flex-start" }}
          onClick={() => setWriting(true)}
        >
          メモを書く
        </Button>
      )}
    </Stack>
  );
}
