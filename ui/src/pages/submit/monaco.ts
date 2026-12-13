// Monaco Editor と monaco-yaml の準備。CDN からは読まず、手元のパッケージをまとめる（オフラインでも動かすため）。
// Monaco の設定はページ全体で1つなので、このモジュールを初めて読んだときに1度だけ行う。
import * as monaco from "monaco-editor/editor";
import EditorWorker from "monaco-editor/editor/editor.worker?worker";
import "monaco-editor/features/register.all";
import "monaco-editor/languages/definitions/yaml/register";
import { configureMonacoYaml } from "monaco-yaml";
import { acceptLegacyWebWorkerOptions } from "./legacyWorker";
import type { JsonSchema } from "./schema";
import YamlWorker from "./yaml.worker?worker";

/** worker を名前（label）から作る。monaco-yaml の worker は yaml、ほかは Monaco の editor.worker。 */
const createWorker = (label: string): Worker => (label === "yaml" ? new YamlWorker() : new EditorWorker());

globalThis.MonacoEnvironment = {
  getWorker: (_moduleId, label) => createWorker(label),
};

// monaco-yaml には、createWebWorker を古い形の引数でも呼べるようにした monaco を渡す（legacyWorker.ts）。
// ほかの API は monaco そのもの。
const monacoForYaml = {
  ...monaco,
  editor: {
    ...monaco.editor,
    createWebWorker: acceptLegacyWebWorkerOptions(monaco.editor.createWebWorker, createWorker),
  },
};

// monaco-yaml は同時に1つしか設定できない（configureMonacoYaml の注意）。
const monacoYaml = configureMonacoYaml(monacoForYaml, { enableSchemaRequest: false, schemas: [] });

/** マニフェストのモデルのファイル名。スキーマはこの名前のモデルに結び付ける。 */
const manifestFile = "submit-manifest.yaml";

export { monaco };

/** マニフェストを編集するモデルの URI。 */
export const manifestUri = monaco.Uri.parse(`inmemory://kaidoku/${manifestFile}`);

/** マニフェストのモデルに、ID が id のスキーマを結び付ける。id か schema がなければ外す。 */
export function setManifestSchema(id: string | undefined, schema: JsonSchema | undefined): Promise<void> {
  return monacoYaml.update({
    enableSchemaRequest: false,
    schemas:
      id && schema
        ? [{ uri: `kaidoku://schemas/${encodeURIComponent(id)}.json`, fileMatch: [`**/${manifestFile}`], schema }]
        : [],
  });
}
