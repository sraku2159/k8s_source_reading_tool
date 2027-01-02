// 関数の完全な名前から、ソースの中の宣言の行を探す（画面を持たない部分）。

/** 完全な名前を分けたもの。receiver はメソッドのレシーバーの型の名前（なければ undefined）。 */
interface FunctionName {
  pkg: string;
  receiver: string | undefined;
  name: string;
}

/** 名前を分ける。無名関数（〜.func1）のように、宣言の行を名前で探せないものは undefined か、宣言のない名前になる。 */
function splitFunctionName(full: string): FunctionName | undefined {
  // 型引数（[...]）の中には / と . が入るので、先に除く。
  const plain = full.replace(/\[.*\]/, "");
  const slash = plain.lastIndexOf("/");
  const m = /^([^.]+)\.(?:(?:\(\*(\w+)\)|(\w+))\.)?(\w+)$/.exec(plain.slice(slash + 1));
  const [, last, pointer, value, name] = m ?? [];
  return last && name ? { pkg: plain.slice(0, slash + 1) + last, receiver: pointer ?? value, name } : undefined;
}

/**
 * パッケージ pkg のファイルが path（リポジトリからの相対パス）にあるか。モジュールの名前は分からないので、パッケージのパスの
 * 終わりが、ファイルのディレクトリと同じかを見る。Kubernetes の staging/src の下はパッケージのパスそのもので、etcd のモジュールの
 * パスは、途中にディレクトリにはないメジャーバージョン（v3）を挟む。
 */
function inPackage(pkg: string, path: string): boolean {
  const dir = path.slice(0, Math.max(path.lastIndexOf("/"), 0)).replace(/^staging\/src\//, "");
  if (dir === "") {
    return false;
  }
  return [pkg, pkg.replace(/\/v\d+\//, "/")].some((p) => p === dir || p.endsWith(`/${dir}`));
}

/**
 * 完全な名前 full の関数の宣言の行（1 から）を、path のファイルの行 lines から探す。別のパッケージの関数と、このファイルに宣言が
 * ない関数（無名関数も）は undefined。関数の名前で置いたブレークポイントは、この行で止まる。
 */
export function functionLine(lines: readonly string[], path: string, full: string): number | undefined {
  const fn = splitFunctionName(full);
  if (!fn || !inPackage(fn.pkg, path)) {
    return undefined;
  }
  const receiver = fn.receiver ? String.raw`\(\s*(?:\w+\s+)?\*?${fn.receiver}(?:\[[^\]]*\])?\s*\)\s*` : "";
  const declaration = new RegExp(String.raw`^func\s+${receiver}${fn.name}\s*[[(]`);
  const i = lines.findIndex((line) => declaration.test(line));
  return i < 0 ? undefined : i + 1;
}
