/*
 * 公式ドキュメントのページの本文（GetDocPage の markdown）を、画面に描く形に分ける純粋な関数（#773）。バックエンドが
 * Hugo のショートコードと HTML を直したあとの、Markdown の一部だけを読む: 見出し、文、リスト、コード、引用、表、横線と、
 * 文の中のコード、リンク、強調。HTML としては読まず、どれも文字として描く（innerHTML は使わない）。
 */

/** 文の中の1つの部分。 */
export type Inline =
  | { type: "text"; text: string }
  | { type: "code"; text: string }
  | { type: "strong"; children: Inline[] }
  | { type: "em"; children: Inline[] }
  | { type: "link"; href: string; children: Inline[] };

/** 本文の1つのまとまり。 */
export type Block =
  | { type: "heading"; level: number; id: string; children: Inline[] }
  | { type: "paragraph"; children: Inline[] }
  | { type: "code"; lang: string; text: string }
  | { type: "quote"; blocks: Block[] }
  | { type: "list"; ordered: boolean; items: Block[][] }
  | { type: "table"; header: Inline[][]; rows: Inline[][][] }
  | { type: "rule" };

/** docs の中のページへのリンクのスキーム（domain.DocLinkScheme）。 */
export const docLinkScheme = "docs:";

/** リンク先 href を、docs の中のページなら path（と見出しの fragment）にする。ほかは undefined。 */
export function docLinkTarget(href: string): { path: string; fragment: string } | undefined {
  if (!href.startsWith(docLinkScheme)) {
    return undefined;
  }
  const rest = href.slice(docLinkScheme.length);
  const hash = rest.indexOf("#");
  return hash < 0 ? { path: rest, fragment: "" } : { path: rest.slice(0, hash), fragment: rest.slice(hash + 1) };
}

/** 外のサイトへのリンク（http と https）か。 */
export function isWebLink(href: string): boolean {
  return /^https?:\/\//.test(href);
}

const fence = /^\s*(```|~~~)\s*([\w+-]*)/;
const headingLine = /^(#{1,6})\s+(.*?)\s*#*\s*$/;
const listItem = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/;
const ruleLine = /^\s*([-*_])(\s*\1){2,}\s*$/;
const tableSeparator = /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/;

/** 本文を、まとまりの並びにする。 */
export function parseMarkdown(text: string): Block[] {
  return parseBlocks(text.replace(/\r\n/g, "\n").split("\n"));
}

function parseBlocks(lines: string[]): Block[] {
  const blocks: Block[] = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    if (line.trim() === "") {
      i++;
      continue;
    }
    const f = fence.exec(line);
    if (f) {
      const end = lines.findIndex((l, j) => j > i && l.trim().startsWith(f[1]));
      const stop = end < 0 ? lines.length : end;
      const indent = line.length - line.trimStart().length;
      blocks.push({
        type: "code",
        lang: f[2],
        text: lines
          .slice(i + 1, stop)
          .map((l) => l.slice(Math.min(indent, l.length - l.trimStart().length)))
          .join("\n"),
      });
      i = stop + 1;
      continue;
    }
    const h = headingLine.exec(line);
    if (h) {
      blocks.push(heading(h[1].length, h[2]));
      i++;
      continue;
    }
    if (ruleLine.test(line)) {
      blocks.push({ type: "rule" });
      i++;
      continue;
    }
    if (line.trimStart().startsWith(">")) {
      const end = until(lines, i, (l) => !l.trimStart().startsWith(">"));
      blocks.push({
        type: "quote",
        blocks: parseBlocks(lines.slice(i, end).map((l) => l.trimStart().replace(/^>\s?/, ""))),
      });
      i = end;
      continue;
    }
    if (listItem.test(line)) {
      const [list, next] = parseList(lines, i);
      blocks.push(list);
      i = next;
      continue;
    }
    if (line.includes("|") && i + 1 < lines.length && tableSeparator.test(lines[i + 1])) {
      const end = until(lines, i + 2, (l) => l.trim() === "" || !l.includes("|"));
      blocks.push({
        type: "table",
        header: tableCells(line).map(parseInline),
        rows: lines.slice(i + 2, end).map((l) => tableCells(l).map(parseInline)),
      });
      i = end;
      continue;
    }
    const end = until(
      lines,
      i + 1,
      (l) =>
        l.trim() === "" || fence.test(l) || headingLine.test(l) || l.trimStart().startsWith(">") || listItem.test(l),
    );
    blocks.push({
      type: "paragraph",
      children: parseInline(
        lines
          .slice(i, end)
          .map((l) => l.trim())
          .join(" "),
      ),
    });
    i = end;
  }
  return blocks;
}

/**
 * 見出し。id は、見出しの末尾の {#id} があればそれ、なければ Hugo と同じく、小文字にして英数字と - のほかを外し、空白を -
 * にしたもの（リンクの #見出し で開く位置）。
 */
function heading(level: number, text: string): Block {
  const custom = /\s*\{#([\w-]+)\}\s*$/.exec(text);
  const body = custom ? text.slice(0, custom.index) : text;
  return { type: "heading", level, id: custom ? custom[1] : headingId(body), children: parseInline(body) };
}

/** 見出しの文字から、Hugo と同じ形の id を作る。 */
export function headingId(text: string): string {
  return text
    .toLowerCase()
    .replace(/[`*_[\]()]/g, "")
    .replace(/[^a-z0-9\s-]/g, "")
    .trim()
    .replace(/\s+/g, "-");
}

/** from から、stop を満たす最初の行の番号（なければ行の数）。 */
function until(lines: string[], from: number, stop: (line: string) => boolean): number {
  for (let j = from; j < lines.length; j++) {
    if (stop(lines[j])) {
      return j;
    }
  }
  return lines.length;
}

/**
 * start の行から始まるリストを読み、リストと、そのあとの行の番号を返す。項目の続きの行は、項目の文の位置まで字下げした
 * 行と、空行のあとの字下げした行。入れ子のリストやコードも、字下げを外してから読む。
 */
function parseList(lines: string[], start: number): [Block, number] {
  const first = listItem.exec(lines[start]);
  const baseIndent = first ? first[1].length : 0;
  const ordered = first ? /\d/.test(first[2]) : false;
  const items: Block[][] = [];
  let i = start;
  while (i < lines.length) {
    const m = listItem.exec(lines[i]);
    if (!m || m[1].length !== baseIndent || /\d/.test(m[2]) !== ordered) {
      break;
    }
    const contentIndent = m[1].length + m[2].length + 1;
    const body = [m[3]];
    let j = i + 1;
    while (j < lines.length) {
      const l = lines[j];
      const indent = l.length - l.trimStart().length;
      if (l.trim() === "") {
        const next = lines.slice(j + 1).find((n) => n.trim() !== "");
        if (next === undefined || next.length - next.trimStart().length < contentIndent) {
          break;
        }
        body.push("");
        j++;
        continue;
      }
      if (indent < Math.min(contentIndent, baseIndent + 2) && (listItem.test(l) || indent <= baseIndent)) {
        break;
      }
      body.push(l.slice(Math.min(contentIndent, indent)));
      j++;
    }
    items.push(parseBlocks(body));
    i = j;
    while (i < lines.length && lines[i].trim() === "") {
      const next = lines.slice(i + 1).find((n) => n.trim() !== "");
      const nm = next === undefined ? null : listItem.exec(next);
      if (!nm || nm[1].length !== baseIndent) {
        break;
      }
      i++;
    }
  }
  return [{ type: "list", ordered, items }, i];
}

/** 表の1行を、列の文字に分ける（両端の | は外す。` の中の | では分けない）。 */
function tableCells(line: string): string[] {
  const cells: string[] = [];
  let cur = "";
  let inCode = false;
  for (const ch of line.trim().replace(/^\|/, "").replace(/\|$/, "")) {
    if (ch === "`") {
      inCode = !inCode;
    }
    if (ch === "|" && !inCode) {
      cells.push(cur.trim());
      cur = "";
      continue;
    }
    cur += ch;
  }
  cells.push(cur.trim());
  return cells;
}

/** 文の中を、コード、リンク、強調に分ける。閉じていない記号は、そのまま文字にする。 */
export function parseInline(text: string): Inline[] {
  const out: Inline[] = [];
  let buf = "";
  const flush = () => {
    if (buf !== "") {
      out.push({ type: "text", text: buf });
      buf = "";
    }
  };
  let i = 0;
  while (i < text.length) {
    const ch = text[i];
    if (ch === "\\" && i + 1 < text.length && /[\\`*_[\]()#>|-]/.test(text[i + 1])) {
      buf += text[i + 1];
      i += 2;
      continue;
    }
    if (ch === "`") {
      const ticks = /^`+/.exec(text.slice(i))?.[0] ?? "`";
      const end = text.indexOf(ticks, i + ticks.length);
      if (end > 0) {
        flush();
        out.push({ type: "code", text: text.slice(i + ticks.length, end).trim() });
        i = end + ticks.length;
        continue;
      }
    }
    if (ch === "[" || (ch === "!" && text[i + 1] === "[")) {
      const link = readLink(text, ch === "!" ? i + 1 : i);
      if (link) {
        flush();
        out.push({ type: "link", href: link.href, children: parseInline(link.label) });
        i = link.end;
        continue;
      }
    }
    if (text.startsWith("**", i) || text.startsWith("__", i)) {
      const mark = text.slice(i, i + 2);
      const end = text.indexOf(mark, i + 2);
      if (end > i + 2) {
        flush();
        out.push({ type: "strong", children: parseInline(text.slice(i + 2, end)) });
        i = end + 2;
        continue;
      }
    }
    if ((ch === "*" || ch === "_") && isEmphasisStart(text, i)) {
      const end = findEmphasisEnd(text, i);
      if (end > 0) {
        flush();
        out.push({ type: "em", children: parseInline(text.slice(i + 1, end)) });
        i = end + 1;
        continue;
      }
    }
    buf += ch;
    i++;
  }
  flush();
  return out;
}

/** start の [ から始まる [label](href) を読む。形が違えば undefined。 */
function readLink(text: string, start: number): { label: string; href: string; end: number } | undefined {
  let depth = 0;
  let close = -1;
  for (let j = start; j < text.length; j++) {
    if (text[j] === "[") {
      depth++;
    } else if (text[j] === "]") {
      depth--;
      if (depth === 0) {
        close = j;
        break;
      }
    }
  }
  if (close < 0 || text[close + 1] !== "(") {
    return undefined;
  }
  const end = text.indexOf(")", close + 2);
  if (end < 0) {
    return undefined;
  }
  const href =
    text
      .slice(close + 2, end)
      .trim()
      .split(/\s+/)[0] ?? "";
  return { label: text.slice(start + 1, close), href, end: end + 1 };
}

/** i の * か _ が強調の始まりか（うしろが空白でなく、_ なら前が英数字でない）。 */
function isEmphasisStart(text: string, i: number): boolean {
  const next = text[i + 1];
  if (next === undefined || /\s/.test(next) || next === text[i]) {
    return false;
  }
  return text[i] === "*" || i === 0 || !/[A-Za-z0-9]/.test(text[i - 1]);
}

/** i で始まる強調の終わりの位置（前が空白でなく、_ ならうしろが英数字でない）。なければ -1。 */
function findEmphasisEnd(text: string, i: number): number {
  const mark = text[i];
  for (let j = i + 2; j < text.length; j++) {
    if (text[j] !== mark || /\s/.test(text[j - 1])) {
      continue;
    }
    if (mark === "_" && j + 1 < text.length && /[A-Za-z0-9]/.test(text[j + 1])) {
      continue;
    }
    return j;
  }
  return -1;
}

/** 文字 text を、name が出てくるところで分ける（大文字と小文字を区別する。name が空なら分けない）。 */
export function splitByName(text: string, name: string): { text: string; match: boolean }[] {
  if (name === "") {
    return [{ text, match: false }];
  }
  const parts: { text: string; match: boolean }[] = [];
  let from = 0;
  for (let at = text.indexOf(name); at >= 0; at = text.indexOf(name, from)) {
    if (at > from) {
      parts.push({ text: text.slice(from, at), match: false });
    }
    parts.push({ text: name, match: true });
    from = at + name.length;
  }
  if (from < text.length || parts.length === 0) {
    parts.push({ text: text.slice(from), match: false });
  }
  return parts;
}
