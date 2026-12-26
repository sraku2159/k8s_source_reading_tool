import { monaco } from "../submit/monaco";
import { semanticLegend } from "../source/sourceTokens";

/*
 * 読む画面のエディタに、gopls の語の種類（semantic tokens）を渡す（docs/decisions/0034-source-token-colors.md）。
 * Monaco の semantic tokens は言語ごとに1つの provider から引くので、モデルごとの語をここで覚え、provider が返す。
 * 語は、渡したときのモデルのバージョン（getVersionId）のときだけ返す。書き換えるとバージョンが進むので、語を外して Monaco の
 * Go の色付け（キーワード、文字列、コメント）だけに戻す。gopls は書き換えた中身を知らないため。
 */

/** モデルの URI ごとの、語と、それを渡したときのモデルのバージョン。 */
const stored = new Map<string, { versionId: number; data: Uint32Array }>();
const changed = new monaco.Emitter<void>();

monaco.languages.registerDocumentSemanticTokensProvider("go", {
  onDidChange: changed.event,
  getLegend: () => semanticLegend,
  provideDocumentSemanticTokens: (model) => {
    const s = stored.get(model.uri.toString());
    return s && s.versionId === model.getVersionId() ? { data: s.data } : null;
  },
  releaseDocumentSemanticTokens: () => {},
});

/** model の語を data（monacoSemanticData の形）にする。undefined なら外す。 */
export function setSemanticTokens(model: monaco.editor.ITextModel, data: readonly number[] | undefined): void {
  const key = model.uri.toString();
  if (data) {
    stored.set(key, { versionId: model.getVersionId(), data: Uint32Array.from(data) });
  } else {
    stored.delete(key);
  }
  changed.fire();
}
