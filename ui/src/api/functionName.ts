/** 関数の名前の短い表示（パッケージのパスの最後の要素から。例: deployment.(*DeploymentController).syncDeployment）。 */
export function shortFunction(fn: string): string {
  const name = fn.split("[", 1)[0] ?? "";
  return fn.slice(name.lastIndexOf("/") + 1);
}

/**
 * 短い関数の名前を、パッケージとレシーバー（owner）と、関数かメソッドの名前（name）に分ける（例:
 * deployment.(*DeploymentController).syncDeployment → deployment.(*DeploymentController) と syncDeployment）。
 * 狭い幅では、同じレシーバーの関数を見分けられるよう name を先に出す。
 */
export function functionParts(short: string): { owner: string; name: string } {
  const m = /^([^.]+(?:\.\([^)]*\))?)\.(.+)$/.exec(short);
  return { owner: m?.[1] ?? "", name: m?.[2] ?? short };
}
