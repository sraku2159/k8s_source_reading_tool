import { useState, type CSSProperties } from "react";
import { useApi } from "../../api/ApiProvider";
import type { OpenSourceResponse, SourceLink } from "../../gen/ui/v1/ui_pb";
import {
  describeSourceError,
  dirtyNote,
  outsideRepositoryNote,
  rangeAround,
  shortCommit,
  tokenize,
  widen,
  type LineRange,
} from "./source";
import { LineDetails } from "./LineDetails";
import { useSourcePage } from "./useSourcePage";

/** 開いている位置。file はフレームのファイル（箱の中の絶対パスでもよい）か、リポジトリからの相対パス。 */
interface SourceLocation {
  file: string;
  line: number;
}

/**
 * スタックのフレームから開くソースコード。component を最後にビルドした参照先の file を、line を中心に出す。
 * 識別子を選ぶと、定義へジャンプでき、実装と呼び出し元の一覧を出せる。定義や実装を開いたら「戻る」で前の位置に
 * 戻れる。その行の permalink を開いたりコピーしたりできる。選んだ行（はじめは開いた行）の周辺情報も出す。
 */
export function SourcePane({ component, file, line }: { component: string; file: string; line: number }) {
  const [history, setHistory] = useState<SourceLocation[]>([{ file, line }]);
  const current = history[history.length - 1] ?? { file, line };
  const open = (link: SourceLink) =>
    setHistory((h) => [...h, { file: link.position?.path ?? "", line: Number(link.position?.line ?? 1n) }]);
  const back = history.length > 1 ? () => setHistory((h) => h.slice(0, -1)) : undefined;
  return (
    <section aria-label="ソースコード" style={{ border: "1px solid #ccc", padding: "0.5em", margin: "0.5em 0" }}>
      {back ? (
        <button type="button" onClick={back}>
          ← 前の位置に戻る
        </button>
      ) : null}
      <SourceAt
        key={`${history.length}\n${current.file}\n${current.line}`}
        component={component}
        location={current}
        onOpen={open}
      />
    </section>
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
      return <p>ソースコードを読んでいます。</p>;
    case "failed":
      return <p role="alert">{page.message}</p>;
    case "outside":
      return <p>{outsideRepositoryNote}</p>;
    case "loaded":
      return <SourceBody component={component} page={page.page} lines={page.lines} onOpen={onOpen} />;
  }
}

/** 選んだ識別子。 */
interface Selection {
  line: number;
  column: number;
  name: string;
}

type NavigationKind = "definition" | "implementations" | "callers";

const navigationWords: Record<NavigationKind, { action: string; noun: string }> = {
  definition: { action: "定義の検索", noun: "定義" },
  implementations: { action: "実装の検索", noun: "実装" },
  callers: { action: "呼び出し元の検索", noun: "呼び出し元" },
};

type Navigation =
  | { state: "idle" }
  | { state: "loading" }
  | { state: "failed"; message: string }
  | { state: "loaded"; title: string; links: SourceLink[] };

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
  const { sources } = useApi();
  const target = Number(page.line);
  const [range, setRange] = useState<LineRange>(() => rangeAround(target, lines.length));
  const [selection, setSelection] = useState<Selection>();
  const [nav, setNav] = useState<Navigation>({ state: "idle" });

  const find = (kind: NavigationKind, sel: Selection) => {
    const position = { path: page.path, line: BigInt(sel.line), column: BigInt(sel.column) };
    const { action, noun } = navigationWords[kind];
    setNav({ state: "loading" });
    const request = {
      definition: () => sources.findDefinition({ component, position }),
      implementations: () => sources.findImplementations({ component, position }),
      callers: () => sources.findCallers({ component, position }),
    }[kind]();
    request.then(
      ({ links }) => {
        // 定義が1つだけなら、そのまま開く。
        if (kind === "definition" && links.length === 1 && links[0]) {
          setNav({ state: "idle" });
          onOpen(links[0]);
          return;
        }
        setNav({ state: "loaded", title: `${sel.name} の${noun}`, links });
      },
      (err: unknown) => setNav({ state: "failed", message: describeSourceError(action, err) }),
    );
  };

  // 周辺情報を出す行。識別子を選んだらその行、まだなら開いた行。
  const detailLine = selection?.line ?? target;
  const shown = lines.slice(range.first - 1, range.last);
  return (
    <>
      <p>
        <code>
          {page.path}:{target}
        </code>{" "}
        （{component}、コミット <code title={page.commit}>{shortCommit(page.commit)}</code>）
      </p>
      <PermalinkLine permalink={page.permalink} />
      {page.dirty ? <p role="note">{dirtyNote}</p> : null}
      {range.first > 1 ? (
        <button type="button" onClick={() => setRange((r) => widen(r, lines.length, "before"))}>
          前の行を出す
        </button>
      ) : null}
      <ol
        aria-label={`${page.path} の ${range.first} 行目から ${range.last} 行目`}
        start={range.first}
        style={{ fontFamily: "monospace", whiteSpace: "pre", overflowX: "auto" }}
      >
        {shown.map((text, i) => {
          const n = range.first + i;
          return (
            <li
              key={n}
              aria-label={`${n} 行目`}
              aria-current={n === target ? "true" : undefined}
              style={n === target ? { background: "#fff3c4" } : undefined}
            >
              {tokenize(text).map((t, j) =>
                t.kind === "text" ? (
                  <span key={j}>{t.text}</span>
                ) : (
                  <button
                    key={j}
                    type="button"
                    tabIndex={-1}
                    aria-pressed={selection?.line === n && selection.column === t.column}
                    style={tokenStyle(selection?.line === n && selection.column === t.column)}
                    onClick={() => {
                      setSelection({ line: n, column: t.column, name: t.text });
                      setNav({ state: "idle" });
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
      {range.last < lines.length ? (
        <button type="button" onClick={() => setRange((r) => widen(r, lines.length, "after"))}>
          後ろの行を出す
        </button>
      ) : null}
      {selection ? (
        <div role="group" aria-label="選んだ識別子">
          選んだ識別子: <code>{selection.name}</code>（{selection.line} 行目）{" "}
          <button type="button" disabled={nav.state === "loading"} onClick={() => find("definition", selection)}>
            定義へ
          </button>{" "}
          <button type="button" disabled={nav.state === "loading"} onClick={() => find("implementations", selection)}>
            実装の一覧
          </button>{" "}
          <button type="button" disabled={nav.state === "loading"} onClick={() => find("callers", selection)}>
            呼び出し元
          </button>
        </div>
      ) : (
        <p>
          識別子を選ぶと、定義へジャンプしたり、実装や呼び出し元の一覧を出したりできます。その行の周辺情報も出します。
        </p>
      )}
      <NavigationResult nav={nav} onOpen={onOpen} />
      <LineDetails key={detailLine} component={component} path={page.path} line={detailLine} />
    </>
  );
}

function tokenStyle(selected: boolean): CSSProperties {
  return {
    border: "none",
    padding: 0,
    margin: 0,
    font: "inherit",
    color: "inherit",
    cursor: "pointer",
    background: selected ? "#cde" : "none",
  };
}

/** その行の permalink を開くリンクと、コピーのボタン。permalink がなければその旨を出す。 */
function PermalinkLine({ permalink }: { permalink: string }) {
  const [copied, setCopied] = useState<string>();
  if (permalink === "") {
    return <p>参照先に https のリモートがないので、permalink はありません。</p>;
  }
  const copy = () => {
    const done = (message: string) => () => setCopied(message);
    const clipboard = typeof navigator === "undefined" ? undefined : navigator.clipboard;
    if (!clipboard) {
      setCopied("コピーできませんでした。リンクを開いて、アドレスをコピーしてください。");
      return;
    }
    clipboard
      .writeText(permalink)
      .then(
        done("permalink をコピーしました。"),
        done("コピーできませんでした。リンクを開いて、アドレスをコピーしてください。"),
      );
  };
  return (
    <p>
      <a href={permalink} target="_blank" rel="noopener noreferrer">
        permalink
      </a>{" "}
      <button type="button" onClick={copy}>
        permalink をコピー
      </button>
      {copied ? <span role="status"> {copied}</span> : null}
    </p>
  );
}

function NavigationResult({ nav, onOpen }: { nav: Navigation; onOpen: (link: SourceLink) => void }) {
  switch (nav.state) {
    case "idle":
      return null;
    case "loading":
      return <p>探しています。</p>;
    case "failed":
      return <p role="alert">{nav.message}</p>;
    case "loaded":
      if (nav.links.length === 0) {
        return <p>{nav.title}は、参照先のリポジトリの中に見つかりませんでした。</p>;
      }
      return (
        <ul aria-label={nav.title}>
          {nav.links.map((link, i) => {
            const where = `${link.position?.path ?? ""}:${(link.position?.line ?? 0n).toString()}`;
            return (
              <li key={i}>
                <button type="button" onClick={() => onOpen(link)}>
                  {where}
                </button>
                {link.permalink ? (
                  <>
                    {" "}
                    <a
                      href={link.permalink}
                      target="_blank"
                      rel="noopener noreferrer"
                      aria-label={`${where} の permalink`}
                    >
                      permalink
                    </a>
                  </>
                ) : null}
              </li>
            );
          })}
        </ul>
      );
  }
}
