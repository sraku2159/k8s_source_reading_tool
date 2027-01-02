import { useCallback, useEffect, useRef, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { FailureNotice } from "../../api/failure";
import type { Loadable } from "../../api/loadable";
import type { Note, NoteLink, Unreadable } from "../../gen/ui/v1/ui_pb";
import { describeNoteError } from "./notes";

/**
 * メモの一覧の状態。並びはバックエンドのまま（書き換えた時刻の新しいものから）。unreadable は、一覧に入っていない読めないメモ。stale は、
 * 読み直しに失敗して前に読んだ一覧を出しているときの、その理由。
 */
export type NoteList = Loadable<{ notes: Note[]; unreadable: Unreadable[]; stale?: FailureNotice }>;

/** メモの操作。どれも、終わったら一覧を読み直し、失敗したらその通知を返す。 */
export interface NoteActions {
  create: (body: string, links: readonly NoteLink[]) => Promise<FailureNotice | undefined>;
  /** note の本文を body にする。relink とどちらも、読んだあとでほかのタブが書き換えていたら、書き換えない。 */
  edit: (note: Note, body: string) => Promise<FailureNotice | undefined>;
  /** note の付いている先を links にする。 */
  relink: (note: Note, links: readonly NoteLink[]) => Promise<FailureNotice | undefined>;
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
      // 前に読めていれば一覧を残す。消すと、書きかけのメモも一緒に消えるため。
      setList((prev) => (next.state === "failed" && prev.state === "loaded" ? { ...prev, stale: next.failure } : next));
    }
  }, [notes]);
  useEffect(() => {
    void read();
  }, [read]);
  // 読み直しを待ってから返す。前のバージョンのメモを出しているあいだに次の操作をして、ほかのタブの書き換えと取り違えないように。
  const act = async (action: string, run: () => Promise<unknown>, conflict?: string) => {
    const failure = await run().then(
      () => undefined,
      (err: unknown) => describeNoteError(action, err, conflict),
    );
    await read();
    return failure;
  };
  const replace = ({ id, revision }: Note, body: string, links: readonly NoteLink[]) =>
    notes.updateNote({ note: { id, body, links: [...links] }, revision });
  const actions: NoteActions = {
    create: (body, links) => act("メモの保存", () => notes.createNote({ note: { body, links: [...links] } })),
    edit: (note, body) =>
      act("メモの保存", () => replace(note, body, note.links), "もう一度保存すると、ここの入力で置き換えます"),
    relink: (note, links) =>
      act("メモの付いている先の変更", () => replace(note, note.body, links), "もう一度押してください"),
    remove: (note) => act("メモの削除", () => notes.deleteNote({ id: note.id })),
  };
  return { list, actions };
}
