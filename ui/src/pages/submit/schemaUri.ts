// monaco-yaml に渡すスキーマの URI。yaml.worker の中の yaml-language-server は、スキーマを登録するときは
// URI を正規化（vscode-uri の URI.parse(uri).toString()）した形で持つが、ファイルに結び付いたスキーマを引くときは
// 渡した URI のまま探す。そのため、正規化で形が変わる URI（例: encodeURIComponent で / を %2F にしたもの）だと
// スキーマが引けず、ホバーの説明もスキーマの補完も出ない（#288）。そこで、正規化しても変わらない形で作る。

/**
 * 種類の ID（kindKey の値。例: /v1/Pod、apps/v1/Deployment）から、スキーマの URI を作る。ID を / で区切った
 * それぞれを符号化して / でつなぐので、/ は %2F にならない。Kubernetes の group、version、kind の名前は英数字と
 * . と - だけなので、符号化しても変わらず、正規化でも変わらない。
 */
export function schemaUri(id: string): string {
  return `kaidoku://schemas/${id.split("/").map(encodeURIComponent).join("/")}.json`;
}
