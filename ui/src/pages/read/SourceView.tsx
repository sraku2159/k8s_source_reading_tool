import { lazy, Suspense } from "react";
import { Loading } from "../../ui/Loading";
import type { BreakpointMark } from "../breakpoint/lineBreakpoints";
import type { SourceTokenSpan } from "../source/sourceTokens";
import type { SourceSelection } from "../source/useSourceNavigation";
import type { LineChanges } from "./lineChanges";

/** 読む画面のソースのエディタが受け取るもの。 */
export interface SourceViewProps {
  /** リポジトリからのパス。読み上げの名前と、色付けの言語に使う。 */
  path: string;
  /** ファイル全体の中身。 */
  content: string;
  /** 今の行（1 から）。色を付け、開いたときに真ん中に出す。 */
  line: number;
  /** 長い行を折り返すか。折り返さないときは、横にスクロールする。 */
  wrap: boolean;
  /** 書き換えられるか。書き換えないときは、カーソルは置けて文字は打てない。 */
  editable: boolean;
  /** コミットのソースから書き換えた行。色を付ける。 */
  changes: LineChanges;
  /**
   * content の語の種類（gopls が返したもの）。変数、関数、型などに色を付ける。まだないときや、content が gopls の
   * 読んだ中身と違うときは undefined にする（キーワードや文字列だけに色を付ける）。
   */
  tokenSpans: readonly SourceTokenSpan[] | undefined;
  /** 書き換えたとき。書き換えたあとのファイル全体の中身を渡す。 */
  onChange: (content: string) => void;
  /** カーソルを識別子に置いたとき。識別子でないところでは呼ばない。 */
  onSelect: (selection: SourceSelection) => void;
  /** Cmd（Mac）か Ctrl を押しながら識別子をクリックしたとき。 */
  onDefinition: (selection: SourceSelection) => void;
  /** 行番号の左に出すブレークポイント。 */
  breakpoints: readonly BreakpointMark[];
  /** 行番号の左を押したときと、F9 を押したとき（カーソルの行）。 */
  onToggleBreakpoint: (line: number) => void;
}

// Monaco は数 MB あるので、読む画面で初めてソースを出すときに読む（データの送信のページの YAML のエディタと同じ）。
const MonacoSourceView = lazy(() => import("./MonacoSourceView"));

/** 読む画面のソースのエディタ（読み込むあいだは、そのことを出す）。jsdom で Monaco は動かないので、テストでは vi.mock で差し替える。 */
export function SourceView(props: SourceViewProps) {
  return (
    <Suspense fallback={<Loading>エディタを読み込み中</Loading>}>
      <MonacoSourceView {...props} />
    </Suspense>
  );
}
