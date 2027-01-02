import { useCallback, useEffect, useRef, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { FailureNotice } from "../../api/failure";
import type { Loadable } from "../../api/loadable";
import type { Note, NoteLink, Unreadable } from "../../gen/ui/v1/ui_pb";
import { describeNoteError } from "./notes";

/** メモの一覧の状態。並びはバックエンドのまま（書き換えた時刻の新しいものから）。unreadable は、一覧に入っていない読めないメモ。 */
export type NoteList = Loadable<{ notes: Note[]; unreadable: Unreadable[] }>;

/** メモの操作。どれも、終わったら一覧を読み直し、失敗したらその通知を返す。 */
export interface NoteActions {
  create: (body: string, links: readonly NoteLink[]) => Promise<FailureNotice | undefined>;
  /** note の本文と付いている先を change にする。読んだあとでほかのタブが書き換えていたら、書き換えない。 */
  update: (note: Note, change: { body?: string; links?: readonly NoteLink[] }) => Promise<FailureNotice | undefined>;
  remove: (note: Note) => Promise<FailureNotice | undefined>;
}

const listFailure = (err: unknown) => describeNoteError("メモの一覧の取得", err);

/** すべてのメモを ListNotes で読み、作る、書き換える、消す。 */
export function useNotes(): { list: NoteList; actions: NoteActions } {
  const { notes } = useApi();
  const [list, setList] = useState<NoteList>({ state: "loading" });
  // 最後に始めた読み込みの結果だけを出す。
  const latest = useRef(0);
  const read = useCallback(async () => {
    latest.current += 1;
    const mine = latest.current;
    const next = await notes.listNotes({}).then(
      (res): NoteList => ({ state: "loaded", notes: res.notes, unreadable: res.unreadable }),
      (err: unknown): NoteList => ({ state: "failed", failure: listFailure(err) }),
    );
    if (latest.current === mine) {
      setList(next);
    }
  }, [notes]);
  useEffect(() => {
    void read();
  }, [read]);
  // 読み直しを待ってから返す。前のバージョンのメモを出しているあいだに次の操作をして、ほかのタブの書き換えと取り違えないように。
  const act = async (action: string, run: () => Promise<unknown>) => {
    const failure = await run().then(
      () => undefined,
      (err: unknown) => describeNoteError(action, err),
    );
    await read();
    return failure;
  };
  const actions: NoteActions = {
    create: (body, links) => act("メモの保存", () => notes.createNote({ note: { body, links: [...links] } })),
    update: (note, { body = note.body, links = note.links }) =>
      act("メモの保存", () =>
        notes.updateNote({ note: { id: note.id, body, links: [...links] }, revision: note.revision }),
      ),
    remove: (note) => act("メモの削除", () => notes.deleteNote({ id: note.id })),
  };
  return { list, actions };
}
