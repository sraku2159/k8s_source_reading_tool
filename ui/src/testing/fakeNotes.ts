import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { TimestampSchema } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { NoteSchema, type Note } from "../gen/ui/v1/ui_pb";
import type { FakeServices } from "./fakeApi";

/**
 * メモを覚えるフェイクの NoteService。作るか書き換えると、時刻を1秒進めてバージョン（revision）を変え、一覧の先頭に置く。UpdateNote の
 * バージョンが今のものと違えば、書き換えずに aborted を返す。notes は今のメモ。
 */
export function createNoteCatalog(initial: readonly MessageInitShape<typeof NoteSchema>[] = []) {
  let notes: Note[] = initial.map((n) => create(NoteSchema, { ...n, revision: n.revision || "r0" } as Note));
  let clock = 2_000_000n;
  let seq = 0;
  const find = (id: string) => {
    const n = notes.find((x) => x.id === id);
    if (!n) {
      throw new ConnectError(`note ${id} not found`, Code.NotFound);
    }
    return n;
  };
  const put = (note: Note | undefined, id: string) => {
    clock += 1n;
    const next: Note = {
      ...(note ?? create(NoteSchema)),
      id,
      updatedAt: create(TimestampSchema, { seconds: clock }),
      revision: `r${clock}`,
    };
    notes = [next, ...notes.filter((n) => n.id !== id)];
    return { note: next };
  };
  const service: NonNullable<FakeServices["notes"]> = {
    listNotes: () => ({ notes }),
    createNote: (req) => put(req.note, `note-${(seq += 1)}`),
    updateNote: (req) => {
      const current = find(req.note?.id ?? "");
      if (req.revision !== current.revision) {
        throw new ConnectError("note was changed after the revision was read", Code.Aborted);
      }
      return put(req.note, current.id);
    },
    deleteNote: (req) => {
      find(req.id);
      notes = notes.filter((n) => n.id !== req.id);
      return {};
    },
  };
  /** ほかのタブからの保存のまね。 */
  const saveElsewhere = (id: string, body: string) => void put({ ...find(id), body }, id);
  return { service, notes: () => notes, saveElsewhere };
}
