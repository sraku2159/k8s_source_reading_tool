import { useComputedColorScheme } from "@mantine/core";
import { useEffect, useEffectEvent, useRef } from "react";
import { useDesignTokens } from "../../ui/useDesignTokens";
import { defineEditorThemes, monaco } from "../submit/monaco";
import "./currentLine.css";
import { currentLineSpan, editorLanguage, identifierAt, isDefinitionClick } from "./sourceReading";
import type { SourceViewProps } from "./SourceView";

/**
 * 読む画面のソースを、読むだけの Monaco Editor で出す。ファイル全体を出し、行番号はファイルの行番号のまま。
 * 今の行に色を付け、開いたときに真ん中に出す。カーソルを置いた識別子を onSelect で、Cmd か Ctrl を押しながら
 * クリックした識別子を onDefinition で返す。React.lazy で読むので、default export にする。
 */
export default function MonacoSourceView({ path, content, line, wrap, onSelect, onDefinition }: SourceViewProps) {
  const host = useRef<HTMLDivElement>(null);
  const editor = useRef<monaco.editor.IStandaloneCodeEditor>(null);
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
      readOnly: true,
      domReadOnly: true,
      ariaLabel: `${path} のソース`,
      automaticLayout: true,
      minimap: { enabled: false },
      scrollBeyondLastLine: false,
      // 今の行の色と紛れないよう、カーソルの行は行番号のところだけに色を付ける。
      renderLineHighlight: "gutter",
      // 外側の関数や if の行を上に固定する表示（sticky scroll）は、その下の行を半分隠し、真ん中に出した今の行の
      // 前後を読みにくくするので使わない。
      stickyScroll: { enabled: false },
      fontFamily,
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
    editor.current = e;
    return () => {
      mouse.dispose();
      cursor.dispose();
      firstLayout?.dispose();
      current.clear();
      e.dispose();
      model.dispose();
      editor.current = null;
    };
  }, [content, path, line, fontFamily]);

  useEffect(() => {
    editor.current?.updateOptions({ wordWrap: wrap ? "on" : "off" });
  }, [wrap]);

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
