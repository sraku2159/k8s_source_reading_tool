import { Loading } from "../component/Loading";
import { createContext, lazy, Suspense, use, type ReactNode } from "react";
import type { JsonSchema } from "./schema";

/** YAML のエディタの部品が受け取るもの。値は親が持ち、編集のたびに onChange で返す。 */
export interface YamlEditorProps {
  /** エディタの名前。読み上げに使う。 */
  label: string;
  value: string;
  onChange: (value: string) => void;
  /** フィールドの説明と補完に使うスキーマ。 */
  schema?: JsonSchema;
  /** スキーマを見分ける ID（種類のキー）。スキーマが変わったら、これも変える。 */
  schemaId?: string;
}

/** YAML のエディタを描く関数。 */
export type RenderYamlEditor = (props: YamlEditorProps) => ReactNode;

// Monaco は数 MB あるので、データの送信のページで初めてエディタを出すときに読む。
const MonacoYamlEditor = lazy(() => import("./MonacoYamlEditor"));

/** 使う YAML のエディタ。デフォルトは Monaco。jsdom で Monaco は動かないので、テストでは差し替える。 */
const YamlEditorContext = createContext<RenderYamlEditor>((props) => <MonacoYamlEditor {...props} />);

/** 子が使う YAML のエディタを、render が描くものに差し替える。 */
export function YamlEditorProvider({ render, children }: { render: RenderYamlEditor; children: ReactNode }) {
  return <YamlEditorContext value={render}>{children}</YamlEditorContext>;
}

/** YAML のエディタ。YamlEditorProvider で決めた部品を出す（読み込むあいだは、そのことを出す）。 */
export function YamlEditor(props: YamlEditorProps) {
  const render = use(YamlEditorContext);
  return <Suspense fallback={<Loading>エディタを読み込み中</Loading>}>{render(props)}</Suspense>;
}
