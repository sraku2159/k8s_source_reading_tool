import { lastRun } from "./causeLines";

/** Go のコンパイルエラー1つ。place はファイルと行（<ファイル>:<行>:<列>）。 */
export interface CompileError {
  place: string;
  message: string;
}

/** go build が書くコンパイルエラーの行。例: pkg/controller/deployment/sync.go:42:5: undefined: x */
const errorLine = /^\s*(\S+\.go:\d+(?::\d+)?): (.+)$/;

/** エラーの続きの行（have (...) と want (...) など）。タブで始まる。 */
const continued = /^\t+\S/;

/**
 * ビルドのログ lines のうち、最後のビルドのコンパイルエラーを、ログの順に返す。make を使うビルドは、失敗すると呼び出しの経路を
 * 最後に何行も書くので、ログの終わりの数行だけでは、どのファイルのどの行がエラーかが分からない。
 */
export function compileErrors(lines: readonly { text: string }[]): CompileError[] {
  const found: CompileError[] = [];
  let open = false;
  for (const { text } of lastRun(lines)) {
    const m = errorLine.exec(text);
    if (m) {
      found.push({ place: m[1], message: m[2] });
      open = true;
    } else if (open && continued.test(text)) {
      found[found.length - 1].message += `\n${text}`;
    } else {
      open = false;
    }
  }
  return found;
}
