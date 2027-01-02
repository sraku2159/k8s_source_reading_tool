import { Box, Button, Group, Paper, Stack, Text } from "@mantine/core";
import { useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import type { OpenSourceResponse, SourceLink } from "../../gen/ui/v1/ui_pb";
import { PaneExpansionProvider, useExpandablePane, usePaneExpansion } from "../../ui/expandedPane";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { usePreference } from "../../ui/preference";
import type { SyntaxKind } from "../../ui/syntax";
import { fontSizePreference } from "./fontSize";
import { outsideRepositoryNote, rangeAround, widen, type LineRange } from "./source";
import { coloredTokens, spansByLine } from "./sourceTokens";
import { LineBreakpointNotes } from "../breakpoint/LineBreakpointNotes";
import { useLineBreakpoints } from "../breakpoint/useLineBreakpoints";
import { BreakpointGutter } from "./BreakpointGutter";
import { Loading } from "../../ui/Loading";
import { LineDetails } from "./LineDetails";
import { SourceHeading } from "./SourceHeading";
import { SourceSizeControls } from "./SourceSizeControls";
import { whyNoNavigation } from "./sourceTrace";
import { NavigationResult, SelectedIdentifier } from "./SourceNavigation";
import { useSourcePage } from "./useSourcePage";
import { useSourceNavigation, type SourceSelection } from "./useSourceNavigation";
import { sourceTokensNote, useSourceTokens } from "./useSourceTokens";
import { FailureAlert, FailureText } from "../../ui/FailureAlert";

/** 開いている位置。file はフレームのファイル（ビルドするコンテナの中の絶対パスでもよい）か、リポジトリからの相対パス。 */
interface SourceLocation {
  file: string;
  line: number;
}

/**
 * スタックのフレームから開くソースコード。component を最後にビルドした参照先（トレースの中では、記録したときのもの）の file を、line を中心に出す。
 * 識別子を選ぶと、定義へジャンプでき、実装と呼び出し元の一覧を出せる。定義や実装を開いたら「戻る」で前の位置に
 * 戻れる。行番号の左を押すと、その行に component のブレークポイントを置き、もう一度押すと外す。その行の
 * permalink を開いたりコピーしたりできる。選んだ行（はじめは開いた行）の周辺情報も出す。文字の大きさを変えられ、
 * ペインを画面いっぱいに広げられる。
 */
export function SourcePane({ component, file, line }: { component: string; file: string; line: number }) {
  const [history, setHistory] = useState<SourceLocation[]>([{ file, line }]);
  const current = history[history.length - 1] ?? { file, line };
  const open = (link: SourceLink) =>
    setHistory((h) => [...h, { file: link.position?.path ?? "", line: Number(link.position?.line ?? 1n) }]);
  const back = history.length > 1 ? () => setHistory((h) => h.slice(0, -1)) : undefined;
  const pane = useExpandablePane();
  return (
    <div style={{ minHeight: pane.heldHeight }}>
      <Paper component="section" aria-label="ソースコード" withBorder p="sm" radius="sm" {...pane.props}>
        <PaneExpansionProvider value={pane.expansion}>
          <Stack gap="xs">
            <Group className="kd-pane-tools" gap="xs">
              {back ? (
                <Button leftSection={<Glyph icon={actionIcons.back} />} variant="default" onClick={back}>
                  前の位置に戻る
                </Button>
              ) : null}
              <Box ml="auto">
                <SourceSizeControls />
              </Box>
            </Group>
            <SourceAt
              key={`${history.length}\n${current.file}\n${current.line}`}
              component={component}
              location={current}
              onOpen={open}
            />
          </Stack>
        </PaneExpansionProvider>
      </Paper>
    </div>
  );
}

/** 1つの位置のソースコード。位置ごとに key で作り直す。 */
function SourceAt({
  component,
  location,
  onOpen,
}: {
  component: string;
  location: SourceLocation;
  onOpen: (link: SourceLink) => void;
}) {
  const page = useSourcePage(component, location.file, location.line);
  switch (page.state) {
    case "loading":
      return <Loading>ソースコードを読んでいます。</Loading>;
    case "failed":
      return <FailureAlert failure={page.failure} />;
    case "outside":
      return <Text size="sm">{outsideRepositoryNote}</Text>;
    case "loaded":
      return <SourceBody component={component} page={page.page} lines={page.lines} onOpen={onOpen} />;
  }
}

function SourceBody({
  component,
  page,
  lines,
  onOpen,
}: {
  component: string;
  page: OpenSourceResponse;
  lines: string[];
  onOpen: (link: SourceLink) => void;
}) {
  const target = Number(page.line);
  const [range, setRange] = useState<LineRange>(() => rangeAround(target, lines.length));
  const [selection, setSelection] = useState<SourceSelection>();
  const blocked = whyNoNavigation(page);
  const { nav, find, reset } = useSourceNavigation(component, page.path, onOpen, blocked);
  const tokens = useSourceTokens(component, page.path, page.edit, blocked);
  const tokensNote = sourceTokensNote(tokens);
  const breakpoints = useLineBreakpoints(component, page, page.content);
  // 行番号の左のうち、Tab で移れる行。上下の矢印キーで動かす。
  const [gutterLine, setGutterLine] = useState(target);
  const byLine = useMemo(() => spansByLine(tokens.state === "loaded" ? tokens.spans : []), [tokens]);

  // 周辺情報を出す行。識別子を選んだらその行、まだなら開いた行。
  const detailLine = selection?.line ?? target;
  const shown = lines.slice(range.first - 1, range.last);
  const [fontSize] = usePreference(fontSizePreference);
  // 画面いっぱいに広げたら、読んでいた行（選んだ行か、開いた行）を真ん中に出す。
  const detailRow = useRef<HTMLLIElement>(null);
  const expanded = usePaneExpansion()?.expanded ?? false;
  useEffect(() => {
    if (expanded) {
      detailRow.current?.scrollIntoView({ block: "center" });
    }
  }, [expanded]);
  return (
    <>
      <SourceHeading component={component} page={page} />
      {tokensNote ? (
        <Text component="div" size="xs" c="dimmed">
          <FailureText failure={tokensNote} />
        </Text>
      ) : null}
      {range.first > 1 ? (
        <WidenButton onClick={() => setRange((r) => widen(r, lines.length, "before"))}>前の行を出す</WidenButton>
      ) : null}
      <LineBreakpointNotes breakpoints={breakpoints} keys="list" />
      <Paper bg="var(--mantine-color-neutral-light)" radius="sm" style={{ overflowX: "auto" }}>
        <Text
          component="ol"
          aria-label={`${page.path} の ${range.first} 行目から ${range.last} 行目`}
          start={range.first}
          ff="monospace"
          fz={fontSize}
          lh={1.6}
          my={4}
          className="kaidoku-source-lines"
          style={{ whiteSpace: "pre", width: "max-content", minWidth: "100%" }}
        >
          {shown.map((text, i) => {
            const n = range.first + i;
            return (
              <li
                key={n}
                ref={n === detailLine ? detailRow : undefined}
                aria-label={`${n} 行目`}
                aria-current={n === target ? "true" : undefined}
                style={{
                  position: "relative",
                  background: n === target ? "var(--mantine-color-highlight-light)" : undefined,
                }}
              >
                <BreakpointGutter
                  line={n}
                  mark={breakpoints.marks.find((m) => m.line === n)}
                  tabbable={n === gutterLine}
                  onToggle={breakpoints.toggle}
                  onFocusLine={setGutterLine}
                />
                {coloredTokens(text, byLine.get(n) ?? []).map((t, j) =>
                  t.kind === "text" ? (
                    <span key={j} style={syntaxStyle(t.color)}>
                      {t.text}
                    </span>
                  ) : (
                    <button
                      key={j}
                      type="button"
                      tabIndex={-1}
                      aria-pressed={selection?.line === n && selection.column === t.column}
                      style={{
                        ...tokenStyle(selection?.line === n && selection.column === t.column),
                        ...syntaxStyle(t.color),
                      }}
                      onClick={() => {
                        setSelection({ line: n, column: t.column, name: t.text });
                        reset();
                      }}
                    >
                      {t.text}
                    </button>
                  ),
                )}
              </li>
            );
          })}
        </Text>
      </Paper>
      {range.last < lines.length ? (
        <WidenButton onClick={() => setRange((r) => widen(r, lines.length, "after"))}>後ろの行を出す</WidenButton>
      ) : null}
      {selection ? (
        <SelectedIdentifier
          selection={selection}
          disabled={nav.state === "loading"}
          onFind={(kind) => find(kind, selection)}
        />
      ) : (
        <Text size="sm" c="dimmed">
          識別子を選ぶと、定義へジャンプしたり、実装や呼び出し元の一覧を出したりできます。その行の周辺情報も出します。
        </Text>
      )}
      <NavigationResult nav={nav} onOpen={onOpen} />
      <LineDetails
        key={detailLine}
        component={component}
        path={page.path}
        line={detailLine}
        traceSource={page.traceSource}
        breakpoints={breakpoints}
      />
    </>
  );
}

/** 表示する行を前か後ろに広げるボタン。 */
function WidenButton({ onClick, children }: { onClick: () => void; children: string }) {
  return (
    <Group>
      <Button variant="subtle" onClick={onClick}>
        {children}
      </Button>
    </Group>
  );
}

/** 語の種類の色（theme.ts の syntaxVariables の CSS 変数）。種類がなければ何も足さない。 */
function syntaxStyle(kind: SyntaxKind | undefined): CSSProperties | undefined {
  return kind ? { color: `var(--kd-syntax-${kind})`, fontStyle: `var(--kd-syntax-${kind}-style)` } : undefined;
}

function tokenStyle(selected: boolean): CSSProperties {
  return {
    border: "none",
    padding: 0,
    margin: 0,
    font: "inherit",
    color: "inherit",
    cursor: "pointer",
    background: selected ? "var(--mantine-color-accent-light)" : "none",
    borderRadius: 2,
  };
}
