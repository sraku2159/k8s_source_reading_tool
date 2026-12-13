import { useEffect, useEffectEvent, useRef } from "react";
import { manifestUri, monaco, setManifestSchema } from "./monaco";
import type { YamlEditorProps } from "./YamlEditor";

/**
 * Monaco Editor と monaco-yaml の YAML のエディタ。スキーマを monaco-yaml に渡し、フィールドにホバーすると説明を、
 * 補完でフィールドと選択肢を出す。React.lazy で読むので、既定の export にする。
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

  // 親の値が変わったら（テンプレートを読んだとき）入れ替える。自分の編集で返した値なら何もしない。
  useEffect(() => {
    const model = editor.current?.getModel();
    if (model && model.getValue() !== value) {
      model.setValue(value);
    }
  }, [value]);

  useEffect(() => {
    void setManifestSchema(schemaId, schema);
  }, [schemaId, schema]);

  return <div ref={host} role="group" aria-label={label} style={{ height: "60vh", border: "1px solid #ccc" }} />;
}
