/** 関数の名前の短い表示（パッケージのパスの最後の要素から。例: deployment.(*DeploymentController).syncDeployment）。 */
export function shortFunction(fn: string): string {
  const name = fn.split("[", 1)[0] ?? "";
  return fn.slice(name.lastIndexOf("/") + 1);
}
