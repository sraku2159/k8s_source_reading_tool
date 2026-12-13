import type { YamlEditorProps } from "../pages/submit/YamlEditor";

/** テスト用の YAML のエディタ。jsdom では Monaco が動かないので、ただの textarea で値を編集する。 */
export function PlainYamlEditor({ label, value, onChange }: YamlEditorProps) {
  return <textarea aria-label={label} value={value} onChange={(e) => onChange(e.target.value)} />;
}
