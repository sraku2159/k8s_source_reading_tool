import { createClient, type Client, type Transport } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { ClusterService, EventService } from "../gen/ui/v1/ui_pb";

/** API を置くパスの頭（internal/adapter/httpapi の APIPrefix）。UI と同じオリジンなので、パスだけでよい。 */
export const apiBaseUrl = "/api";

/** バックエンドの API への通り道。テストでは connect-es の createRouterTransport で偽のサーバーに替える。 */
export function createApiTransport(baseUrl: string = apiBaseUrl): Transport {
  return createConnectTransport({ baseUrl });
}

/** クラスタの状態を見ることと、起動、停止、データの初期化（api/ui/v1 の ClusterService）。 */
export type ClusterClient = Client<typeof ClusterService>;

/** UI へのイベントの配信（api/ui/v1 の EventService）。流れは watchEvents で読む。 */
export type EventClient = Client<typeof EventService>;

export function createClusterClient(transport: Transport): ClusterClient {
  return createClient(ClusterService, transport);
}

export function createEventClient(transport: Transport): EventClient {
  return createClient(EventService, transport);
}
