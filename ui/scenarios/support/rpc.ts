// kaidoku.ui.v1 の RPC の URL。シナリオから呼ぶときと、画面が呼んだことを見分けるときの両方で使う。

/** service（例: ClusterService）の method の RPC のパス。画面のクライアントが呼ぶものと同じ（rpc.test.ts が比べる）。 */
export function rpcPath(service: string, method: string): string {
  return `/api/kaidoku.ui.v1.${service}/${method}`;
}

/** url（オリジンを含む）が、service の method の RPC の呼び出しか。 */
export function isCallOf(url: string, service: string, method: string): boolean {
  return new URL(url).pathname === rpcPath(service, method);
}
