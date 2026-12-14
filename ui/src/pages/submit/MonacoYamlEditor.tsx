import { useComputedColorScheme } from "@mantine/core";
import { useEffect, useEffectEvent, useRef } from "react";
import { useDesignTokens } from "../../ui/useDesignTokens";
import { defineEditorThemes, manifestUri, monaco, setManifestSchema } from "./monaco";
import { changedRange } from "./textDiff";
import type { YamlEditorProps } from "./YamlEditor";

/**
 * Monaco Editor と monaco-yaml の YAML のエディタ。スキーマを monaco-yaml に渡し、フィールドにホバーすると説明を、
 * 補完でフィールドと選択肢を出す。React.lazy で読むので、default export にする。
 */
export default function MonacoYamlEditor({ label, value, onChange, schema, schemaId }: YamlEditorProps) {
  const host = useRef<HTMLDivElement>(null);
  const editor = useRef<monaco.editor.IStandaloneCodeEditor>(null);
  const emitChange = useEffectEvent(onChange);

  // エディタとモデルは、部品が出ているあいだ1つずつ作る。
  useEffect(() => {
    if (!host.current) {
      return;
    }
    const model = monaco.editor.createModel("", "yaml", manifestUri);
    const e = monaco.editor.create(host.current, {
      model,
      automaticLayout: true,
      minimap: { enabled: false },
      scrollBeyondLastLine: false,
      tabSize: 2,
    });
    const sub = e.onDidChangeModelContent(() => emitChange(e.getValue()));
    editor.current = e;
    return () => {
      sub.dispose();
      e.dispose();
      model.dispose();
      editor.current = null;
    };
  }, []);

  useEffect(() => {
    editor.current?.updateOptions({ ariaLabel: label });
  }, [label]);

  // エディタの色を、画面の色（明るい・暗い）に合わせる。テーマはトークンから作って登録し（defineEditorThemes）、
  // 名前はトークン（editor）から選ぶ。Monaco のテーマはページの中のすべてのエディタに効く。
  const colorScheme = useComputedColorScheme("dark");
  const tokens = useDesignTokens();
  useEffect(() => {
    defineEditorThemes(tokens);
    monaco.editor.setTheme(tokens.editor[colorScheme]);
  }, [tokens, colorScheme]);

  // 親の値が変わったら（テンプレートを読んだときと、フォームで編集したとき）、変わった部分だけを置き換える。
  // 全部を入れ替えないので、カーソルとスクロールの位置が残り、置き換えも元に戻せる。自分の編集で返した値なら何もしない。
  useEffect(() => {
    const model = editor.current?.getModel();
    const current = model?.getValue();
    if (!model || current === undefined || current === value) {
      return;
    }
    const { start, end, text } = changedRange(current, value);
    const range = monaco.Range.fromPositions(model.getPositionAt(start), model.getPositionAt(end));
    model.pushEditOperations([], [{ range, text }], () => null);
  }, [value]);

  useEffect(() => {
    void setManifestSchema(schemaId, schema);
  }, [schemaId, schema]);

  // 枠の色と角の丸みは Mantine の CSS 変数で決める（ダークモードで色が変わるように）。ホバーと補完の表示が枠の外へはみ出せるよう、overflow は変えない。
  return (
    <div
      ref={host}
      role="group"
      aria-label={label}
      style={{
        height: "60vh",
        border: "1px solid var(--mantine-color-default-border)",
        borderRadius: "var(--mantine-radius-sm)",
      }}
    />
  );
}
