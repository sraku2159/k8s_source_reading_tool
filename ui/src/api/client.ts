import { createClient, type Client, type Transport } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import {
  BreakpointService,
  CaptureService,
  DetailedFunctionService,
  DiskService,
  ClusterService,
  EventService,
  FeatureService,
  GoalService,
  ObjectService,
  ProbeService,
  SourceEditService,
  SourceService,
  SnapshotService,
  TraceService,
} from "../gen/ui/v1/ui_pb";
import { ReleaseService } from "../gen/ui/v1/release_pb";
import { ToolSettingsService } from "../gen/ui/v1/settings_pb";

/** API を置くパスの頭（internal/adapter/httpapi の APIPrefix）。UI と同じオリジンなので、パスだけでよい。 */
export const apiBaseUrl = "/api";

/** バックエンドの API への通り道。テストでは connect-es の createRouterTransport でフェイクのサーバーに替える。 */
export function createApiTransport(baseUrl: string = apiBaseUrl): Transport {
  return createConnectTransport({ baseUrl });
}

/** クラスタの状態を見ることと、起動、停止、データの初期化（api/ui/v1 の ClusterService）。 */
export type ClusterClient = Client<typeof ClusterService>;

/** データの送信（api/ui/v1 の ObjectService）。種類の一覧、テンプレートとスキーマ、作成、更新、削除、patch、apply の送信。 */
export type ObjectClient = Client<typeof ObjectService>;

/** 保存したトレースの表示（api/ui/v1 の TraceService）。一覧、1つのトレース、ステップの値。 */
export type TraceClient = Client<typeof TraceService>;

/** スナップショット（api/ui/v1 の SnapshotService）。取る、一覧、消す。 */
export type SnapshotClient = Client<typeof SnapshotService>;

/** 詳しく記録する関数の入口で取ったスナップショット（api/ui/v1 の CaptureService）。一覧、消す、開いて読む。 */
export type CaptureClient = Client<typeof CaptureService>;

/** ブレークポイント（api/ui/v1 の BreakpointService）。置く、外す、一覧、止まったところのスタックと値、続き。 */
export type BreakpointClient = Client<typeof BreakpointService>;

/** 詳しく記録する関数（api/ui/v1 の DetailedFunctionService）。一覧、指定（スナップショットを取る回数の変更）、解除。 */
export type DetailedFunctionClient = Client<typeof DetailedFunctionService>;

/** ソースコードの閲覧（api/ui/v1 の SourceService）。フレームのファイルを開く、定義、実装の一覧。 */
export type SourceClient = Client<typeof SourceService>;

/** UI へのイベントの配信（api/ui/v1 の EventService）。ストリームは watchEvents で読む。 */
export type EventClient = Client<typeof EventService>;

export function createClusterClient(transport: Transport): ClusterClient {
  return createClient(ClusterService, transport);
}

export function createEventClient(transport: Transport): EventClient {
  return createClient(EventService, transport);
}

export function createObjectClient(transport: Transport): ObjectClient {
  return createClient(ObjectService, transport);
}

export function createTraceClient(transport: Transport): TraceClient {
  return createClient(TraceService, transport);
}

export function createSnapshotClient(transport: Transport): SnapshotClient {
  return createClient(SnapshotService, transport);
}

export function createCaptureClient(transport: Transport): CaptureClient {
  return createClient(CaptureService, transport);
}

export function createBreakpointClient(transport: Transport): BreakpointClient {
  return createClient(BreakpointService, transport);
}

export function createDetailedFunctionClient(transport: Transport): DetailedFunctionClient {
  return createClient(DetailedFunctionService, transport);
}

/** 観測する箇所（api/ui/v1 の ProbeService）。一覧、足す、外す、戻す。 */
export type ProbeClient = Client<typeof ProbeService>;

export function createProbeClient(transport: Transport): ProbeClient {
  return createClient(ProbeService, transport);
}

/** ディスクの使用量の一覧と、ビルドの前の空きの見込み（api/ui/v1 の DiskService）。 */
export type DiskClient = Client<typeof DiskService>;

export function createDiskClient(transport: Transport): DiskClient {
  return createClient(DiskService, transport);
}

/** 使える機能の一覧と、外の定義（api/ui/v1 の FeatureService）。一覧、外の定義の報告、読み直し。 */
export type FeatureClient = Client<typeof FeatureService>;

export function createFeatureClient(transport: Transport): FeatureClient {
  return createClient(FeatureService, transport);
}

/** ソースのリポジトリの正式リリースの一覧（api/ui/v1 の ReleaseService）。 */
export type ReleaseClient = Client<typeof ReleaseService>;

export function createReleaseClient(transport: Transport): ReleaseClient {
  return createClient(ReleaseService, transport);
}

/** ツール全体の設定（api/ui/v1 の ToolSettingsService）。 */
export type ToolSettingsClient = Client<typeof ToolSettingsService>;

export function createToolSettingsClient(transport: Transport): ToolSettingsClient {
  return createClient(ToolSettingsService, transport);
}

export function createSourceClient(transport: Transport): SourceClient {
  return createClient(SourceService, transport);
}

/** ソースを書き換えたバージョン（api/ui/v1 の SourceEditService）。バージョンを残す、一覧、中身を読む。 */
export type SourceEditClient = Client<typeof SourceEditService>;

export function createSourceEditClient(transport: Transport): SourceEditClient {
  return createClient(SourceEditService, transport);
}

/** ゴール（api/ui/v1 の GoalService）。作る、一覧、読む、書き換える、消す、開く（今のゴールにする）、やめる、今のゴール。 */
export type GoalClient = Client<typeof GoalService>;

export function createGoalClient(transport: Transport): GoalClient {
  return createClient(GoalService, transport);
}
