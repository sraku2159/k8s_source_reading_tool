import type { SourceViewProps } from "../pages/read/SourceView";
import { splitLines, tokenize } from "../pages/source/source";

/**
 * テストで Monaco のエディタの代わりに出す、読む画面のソースのエディタ。jsdom で Monaco は動かないので、
 * vi.mock で read/MonacoSourceView と差し替える。識別子をボタンにし、押すとカーソルを置いたとき（onSelect）の、
 * Ctrl か Cmd を押しながら押すと定義へ飛ぶクリック（onDefinition）の呼び出しをまねる。書き換えられるときは、
 * 書き換え（onChange）をまねる入力フィールドも出す。色を付ける行（changes）は、行の並びとは別の並びに出す。渡された語の
 * 種類（tokenSpans）の数は、行の並びの data-tokens に出す（渡されていなければ none）。行ごとに、行番号の左を押したこと
 * （onToggleBreakpoint）をまねるボタンを置き、ブレークポイント（breakpoints）の種類を data-breakpoint に出す。
 */
export function FakeSourceView({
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
  breakpoints,
  onToggleBreakpoint,
}: SourceViewProps) {
  return (
    <>
      {editable ? (
        <textarea aria-label={`${path} の書き換え`} defaultValue={content} onChange={(e) => onChange(e.target.value)} />
      ) : null}
      {changes.changed.length > 0 || changes.removedBefore.length > 0 ? (
        <ul aria-label={`${path} の書き換えた所`}>
          {changes.changed.map((n) => (
            <li key={`c${n.toString()}`}>{`${n.toString()} 行目を書き換えた`}</li>
          ))}
          {changes.removedBefore.map((n) => (
            <li key={`r${n.toString()}`}>{`${n.toString()} 行目の前の行を消した`}</li>
          ))}
        </ul>
      ) : null}
      <ol
        aria-label={`${path} のソース`}
        data-wrap={wrap ? "on" : "off"}
        data-tokens={tokenSpans ? tokenSpans.length.toString() : "none"}
      >
        {splitLines(content).map((text, i) => {
          const n = i + 1;
          return (
            <li key={n} aria-label={`${n} 行目`} aria-current={n === line ? "true" : undefined}>
              <button
                type="button"
                aria-label={`${n} 行目の行番号の左`}
                data-breakpoint={breakpoints.find((b) => b.line === n)?.kind ?? "none"}
                onClick={() => onToggleBreakpoint(n)}
              />
              {tokenize(text).map((t, j) =>
                t.kind === "text" ? (
                  <span key={j}>{t.text}</span>
                ) : (
                  <button
                    key={j}
                    type="button"
                    onClick={(event) => {
                      const selection = { line: n, column: t.column, name: t.text };
                      if (event.metaKey || event.ctrlKey) {
                        onDefinition(selection);
                      } else {
                        onSelect(selection);
                      }
                    }}
                  >
                    {t.text}
                  </button>
                ),
              )}
            </li>
          );
        })}
      </ol>
    </>
  );
}
