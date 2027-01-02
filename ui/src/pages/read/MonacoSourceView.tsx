import { useComputedColorScheme } from "@mantine/core";
import { useEffect, useEffectEvent, useLayoutEffect, useRef } from "react";
import { usePaneExpansion } from "../../ui/expandedPane";
import { usePreference } from "../../ui/preference";
import { useDesignTokens } from "../../ui/useDesignTokens";
import { defineEditorThemes, monaco } from "../submit/monaco";
import "./currentLine.css";
import { lineMarks, type LineChanges, type LineMark } from "./lineChanges";
import { fontSizePreference } from "../source/fontSize";
import { monacoSemanticData } from "../source/sourceTokens";
import { setSemanticTokens } from "./semanticTokens";
import {
  currentLineSpan,
  editorLanguage,
  editorReadOnly,
  identifierAt,
  isDefinitionClick,
  middleLine,
  sourceEditorOptions,
} from "./sourceReading";
import type { SourceViewProps } from "./SourceView";

/**
 * 読む画面のソースを Monaco Editor で出す。ファイル全体を出し、行番号はファイルの行番号のまま。
 * 今の行に色を付け、開いたときに真ん中に出す。カーソルを置いた識別子を onSelect で、Cmd か Ctrl を押しながら
 * クリックした識別子を onDefinition で返す。editable のときは書き換えられ、書き換えたあとの中身を onChange で返す。
 * コミットのソースから書き換えた行（changes）に色を付ける。語の種類（tokenSpans）があれば、変数や関数などにも色を付ける。
 * React.lazy で読むので、default export にする。
 */
export default function MonacoSourceView({
  path,
  content,
  line,
  wrap,
  editable,
  changes,
  tokenSpans,
  onChange,
  onSelect,
  onDefinition,
}: SourceViewProps) {
  const host = useRef<HTMLDivElement>(null);
  const editor = useRef<monaco.editor.IStandaloneCodeEditor>(null);
  // 書き換えた行の色。エディタを作るたびに作り、changes が変わったら付け直す。
  const marks = useRef<monaco.editor.IEditorDecorationsCollection>(null);
  const changesNow = useEffectEvent(() => changes);
  // エディタを作るときの折り返し。作り直さずに切り替えるので、作る effect の依存には入れない。
  const wrapAtCreate = useRef(wrap);
  // ソースコードの文字の大きさ。エディタを作り直さずに変えるので、作る effect の依存には入れない。
  const [fontSize] = usePreference(fontSizePreference);
  const fontSizeAtCreate = useRef(fontSize);
  // エディタを作るときに書き換えられるか。作り直さずに切り替えるので、作る effect の依存には入れない。
  const editableAtCreate = useRef(editable);
  const change = useEffectEvent(onChange);
  const select = useEffectEvent(onSelect);
  const jump = useEffectEvent(onDefinition);
  const tokens = useDesignTokens();
  const fontFamily = tokens.font.monospace;

  // エディタとモデルは、部品が出ているあいだ1つずつ作る。位置を変えるときは、呼ぶ側が key で作り直す。
  useEffect(() => {
    if (!host.current) {
      return;
    }
    const model = monaco.editor.createModel(content, editorLanguage(path));
    const e = monaco.editor.create(host.current, {
      model,
      ...sourceEditorOptions(
        path,
        fontFamily,
        fontSizeAtCreate.current,
        wrapAtCreate.current,
        editableAtCreate.current,
      ),
    });
    const span = currentLineSpan(line, model.getLineCount());
    const current = e.createDecorationsCollection([
      {
        range: span,
        options: {
          isWholeLine: true,
          className: "kaidoku-current-line",
          marginClassName: "kaidoku-current-line-margin",
        },
      },
    ]);
    marks.current = e.createDecorationsCollection(markDecorations(changesNow(), model.getLineCount()));
    const reveal = () => e.revealLineInCenter(span.startLineNumber);
    e.setPosition({ lineNumber: span.startLineNumber, column: 1 });
    reveal();
    // 作ったときに高さがまだ決まっていなければ、最初に大きさが決まったときに、もう1度真ん中に出す。
    const firstLayout =
      e.getLayoutInfo().height === 0
        ? e.onDidLayoutChange(() => {
            reveal();
            firstLayout?.dispose();
          })
        : undefined;

    const selectionAt = (position: monaco.IPosition | null) =>
      position
        ? identifierAt(model.getLineContent(position.lineNumber), position.lineNumber, position.column)
        : undefined;
    // 開いたときに置いたカーソル（source が api）では選ばない。
    const cursor = e.onDidChangeCursorPosition((ev) => {
      const selection = ev.source === "api" ? undefined : selectionAt(ev.position);
      if (selection) {
        select(selection);
      }
    });
    const mouse = e.onMouseDown((ev) => {
      if (ev.target.type !== monaco.editor.MouseTargetType.CONTENT_TEXT || !isDefinitionClick(ev.event)) {
        return;
      }
      const selection = selectionAt(ev.target.position);
      if (selection) {
        jump(selection);
      }
    });
    const edits = model.onDidChangeContent(() => change(model.getValue()));
    editor.current = e;
    return () => {
      edits.dispose();
      mouse.dispose();
      cursor.dispose();
      firstLayout?.dispose();
      current.clear();
      marks.current?.clear();
      marks.current = null;
      setSemanticTokens(model, undefined);
      e.dispose();
      model.dispose();
      editor.current = null;
    };
  }, [content, path, line, fontFamily]);

  // 折り返しを切り替えたときは、画面のいちばん上に出ていた行を、切り替えたあとも上に出す（読んでいたところを保つ）。
  useEffect(() => {
    wrapAtCreate.current = wrap;
    const e = editor.current;
    if (!e) {
      return;
    }
    const wordWrap = wrap ? "on" : "off";
    if (e.getRawOptions().wordWrap === wordWrap) {
      return;
    }
    const top = e.getVisibleRanges()[0]?.startLineNumber;
    e.updateOptions({ wordWrap });
    if (top !== undefined) {
      e.setScrollTop(e.getTopForLineNumber(top));
    }
  }, [wrap]);

  // 文字の大きさを変えても、エディタの真ん中に見えていた行を真ん中に保つ。
  useEffect(() => {
    fontSizeAtCreate.current = fontSize;
    const e = editor.current;
    if (e && e.getRawOptions().fontSize !== fontSize) {
      keepMiddleLine(e, () => e.updateOptions({ fontSize }));
    }
  }, [fontSize]);

  // ペインを画面いっぱいに広げたときと戻したときも、同じ行を真ん中に保つ。エディタが自分で大きさを測り直す前に呼ぶ。
  const expanded = usePaneExpansion()?.expanded ?? false;
  const laidOutExpanded = useRef(expanded);
  useLayoutEffect(() => {
    const e = editor.current;
    if (e && laidOutExpanded.current !== expanded) {
      keepMiddleLine(e, () => e.layout());
    }
    laidOutExpanded.current = expanded;
  }, [expanded]);

  // 書き換えたら、書き換えた行の色を付け直す。
  useEffect(() => {
    const model = editor.current?.getModel();
    if (model) {
      marks.current?.set(markDecorations(changes, model.getLineCount()));
    }
  }, [changes]);

  // 語の種類を、エディタのモデルに渡す。エディタを作り直したとき（content が替わったとき）も渡し直す。
  useEffect(() => {
    const model = editor.current?.getModel();
    if (model) {
      setSemanticTokens(model, tokenSpans ? monacoSemanticData(tokenSpans, model.getLinesContent()) : undefined);
    }
  }, [tokenSpans, content, path, line, fontFamily]);

  // 書き換えられるかを切り替えたときは、エディタを作り直さずに設定だけ変える（書き換えた中身とカーソルを保つ）。
  useEffect(() => {
    editableAtCreate.current = editable;
    editor.current?.updateOptions(editorReadOnly(editable));
  }, [editable]);

  // エディタの色を、画面の色（明るい・暗い）に合わせる。テーマはトークンから作って登録し（defineEditorThemes）、
  // 名前はトークン（editor）から選ぶ。
  const colorScheme = useComputedColorScheme("light");
  const editorTheme = tokens.editor[colorScheme];
  useEffect(() => {
    defineEditorThemes(tokens);
    monaco.editor.setTheme(editorTheme);
  }, [tokens, editorTheme]);

  // 親の大きさいっぱいに出す。親（ReadSource）が、真ん中のパネルの残りの高さを渡す。パネルの幅や高さが変わったら、
  // automaticLayout で描き直す。
  return (
    <div
      ref={host}
      style={{
        position: "absolute",
        inset: 0,
        border: "1px solid var(--mantine-color-default-border)",
        borderRadius: "var(--mantine-radius-sm)",
      }}
    />
  );
}

/** change の前にエディタの真ん中に見えていた行を、change のあとも真ん中に出す。 */
function keepMiddleLine(e: monaco.editor.IStandaloneCodeEditor, change: () => void): void {
  const middle = middleLine(e.getVisibleRanges());
  change();
  if (middle !== undefined) {
    e.revealLineInCenter(middle);
  }
}

/** 色の種類ごとの、行の飾りの CSS のクラス（currentLine.css）。 */
const markOptions: Record<LineMark, monaco.editor.IModelDecorationOptions> = {
  edited: { isWholeLine: true, className: "kaidoku-edited-line", linesDecorationsClassName: "kaidoku-edited-gutter" },
  removedBefore: { isWholeLine: true, className: "kaidoku-removed-before" },
  removedAfter: { isWholeLine: true, className: "kaidoku-removed-after" },
};

/** changes を、lineCount 行のモデルに付ける飾りにする。 */
function markDecorations(changes: LineChanges, lineCount: number): monaco.editor.IModelDeltaDecoration[] {
  return lineMarks(changes, lineCount).map(({ line, mark }) => ({
    range: new monaco.Range(line, 1, line, 1),
    options: markOptions[mark],
  }));
}
