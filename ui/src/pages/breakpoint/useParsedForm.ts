import { useState, type FormEvent } from "react";

/** 打った文字を読んだ結果。読めなければ、誤りの文を持つ。 */
export type Parsed<T> = { ok: true; value: T } | { ok: false; message: string };

/**
 * 1つの文字の入力を読んで送るフォームの状態（ブレークポイントの位置、詳しく記録する関数の名前）。送るときに parse で読み、
 * 読めなければ誤りの文を出して送らない。読めたら send に渡し、送っているあいだは busy にする。send が成功（true）
 * したら入力を空にし、失敗したら打った文字を残す。
 */
export function useParsedForm<T>(
  parse: (text: string) => Parsed<T>,
  send: (value: T) => Promise<boolean>,
  initial = "",
) {
  const [text, setText] = useState(initial);
  const [inputError, setInputError] = useState<string>();
  const [busy, setBusy] = useState(false);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const parsed = parse(text);
    if (!parsed.ok) {
      setInputError(parsed.message);
      return;
    }
    setInputError(undefined);
    setBusy(true);
    void send(parsed.value).then((ok) => {
      setBusy(false);
      if (ok) {
        setText("");
      }
    });
  };

  return { text, setText, inputError, busy, submit };
}
