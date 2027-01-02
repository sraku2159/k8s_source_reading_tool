import { Button, Chip, Group, NativeSelect, Stack, Text, TextInput, Title } from "@mantine/core";
import { useState } from "react";
import type { Goal, Note } from "../gen/ui/v1/ui_pb";
import { EmptyState } from "../ui/EmptyState";
import { FailureAlert } from "../ui/FailureAlert";
import { Glyph } from "../ui/Glyph";
import { actionIcons } from "../ui/icons";
import { Loading } from "../ui/Loading";
import { UnreadableNotice } from "../ui/UnreadableNotice";
import { useGoals } from "./goal/useGoals";
import { NoteCard } from "./notes/NoteCard";
import { NoteForm } from "./notes/NoteForm";
import { filterNotes, noFilter, noteKinds, noteRefs, type NoteFilter } from "./notes/notes";
import { useNotes, type NoteActions } from "./notes/useNotes";

/**
 * メモの一覧（docs/decisions/0043-notes.md）。すべてのメモを、書き換えた時刻の新しいものから並べ、本文や付いている先の名前、付いている
 * 先の種類、ソースコードのバージョンで絞る。どこにも付けないメモもここで書ける。
 */
export function NoteListPage() {
  const { list, actions } = useNotes();
  const goals = useGoals().list;
  const [writing, setWriting] = useState(false);
  return (
    <Stack component="section" gap="md">
      <Title order={1} size="h2">
        メモ
      </Title>
      <Text size="sm" c="dimmed">
        ゴール、サブゴール、トレースのステップ、ソースコードの行に付けたメモを、すべてここに並べます。付いている先を押すと、そのページを開きます。
      </Text>
      {writing ? (
        <NoteForm
          label="どこにも付けないメモ"
          onSave={(body) => actions.create(body, [])}
          onDone={() => setWriting(false)}
        />
      ) : (
        <Button
          variant="default"
          leftSection={<Glyph icon={actionIcons.add} />}
          style={{ alignSelf: "flex-start" }}
          onClick={() => setWriting(true)}
        >
          メモを書く
        </Button>
      )}
      {list.state === "loading" ? <Loading>メモを取得中</Loading> : null}
      {list.state === "failed" ? <FailureAlert failure={list.failure} /> : null}
      {list.state === "loaded" ? (
        <>
          <FailureAlert failure={list.stale} />
          <UnreadableNotice items={list.unreadable} />
          {list.notes.length > 0 ? (
            <FilteredNotes
              notes={list.notes}
              goals={goals.state === "loaded" ? goals.goals : undefined}
              actions={actions}
            />
          ) : list.unreadable.length === 0 ? (
            <EmptyState>メモはまだありません。ここか、ゴールのページで書けます。</EmptyState>
          ) : null}
        </>
      ) : null}
    </Stack>
  );
}

/** 絞り込みの入力と、当てはまるメモ。 */
function FilteredNotes({
  notes,
  goals,
  actions,
}: {
  notes: readonly Note[];
  goals: readonly Goal[] | undefined;
  actions: NoteActions;
}) {
  const [filter, setFilter] = useState<NoteFilter>(noFilter);
  const change = (patch: Partial<NoteFilter>) => setFilter((prev) => ({ ...prev, ...patch }));
  const refs = noteRefs(notes);
  const shown = filterNotes(notes, filter, goals);
  return (
    <>
      <Group gap="sm" align="flex-end">
        <TextInput
          label="メモを探す"
          placeholder="本文、ゴール、ファイル、関数の名前"
          value={filter.query}
          onChange={(e) => change({ query: e.currentTarget.value })}
          style={{ flex: "1 1 18em" }}
        />
        {refs.length > 0 ? (
          <NativeSelect
            label="ソースコードのバージョン"
            data={[{ value: "", label: "すべて" }, ...refs]}
            value={filter.ref}
            onChange={(e) => change({ ref: e.currentTarget.value })}
          />
        ) : null}
      </Group>
      <Chip.Group value={filter.kind} onChange={(kind) => change({ kind: kind as NoteFilter["kind"] })}>
        <Group gap="xs" role="group" aria-label="付いている先の種類">
          {noteKinds.map((k) => (
            <Chip key={k.value} value={k.value} size="sm">
              {k.label}
            </Chip>
          ))}
        </Group>
      </Chip.Group>
      <Text size="sm" c="dimmed" role="status">
        {notes.length} 件のうち {shown.length} 件を出しています。
      </Text>
      {shown.length === 0 ? (
        <EmptyState kind="no-match">当てはまるメモはありません。</EmptyState>
      ) : (
        <Stack component="ul" aria-label="メモ" gap="sm" m={0} p={0} style={{ listStyle: "none" }}>
          {shown.map((n) => (
            <NoteCard key={n.id} note={n} goals={goals} actions={actions} />
          ))}
        </Stack>
      )}
    </>
  );
}
