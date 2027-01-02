// kaidoku.ui.v1 の RPC の要求を作る部品。シナリオから呼ぶときと、画面が呼んだことを見分けるときの両方で使う。
import { create, toJson, type DescMessage, type JsonValue, type MessageInitShape } from "@bufbuild/protobuf";
import { ReleaseService } from "../../src/gen/ui/v1/release_pb";
import {
  BreakpointService,
  CaptureService,
  ClusterService,
  DetailedFunctionService,
  DiskService,
  GoalService,
  NoteService,
  ObjectService,
  ProbeService,
  SnapshotService,
  SourceEditService,
  SourceService,
  TraceService,
} from "../../src/gen/ui/v1/ui_pb";

const services = {
  BreakpointService,
  CaptureService,
  ClusterService,
  DetailedFunctionService,
  DiskService,
  GoalService,
  NoteService,
  ObjectService,
  ProbeService,
  ReleaseService,
  SnapshotService,
  SourceEditService,
  SourceService,
  TraceService,
};

type Services = typeof services;
type ServiceName = keyof Services;

type Methods<S extends ServiceName> = Services[S]["method"];

/** service S の RPC の名前（例: ClusterService なら GetStatus など）。 */
export type MethodName<S extends ServiceName> = Capitalize<keyof Methods<S> & string>;

/** service S の method M の要求の項目。項目の名前と型は、生成したコード（src/gen）で決まる。 */
export type RequestOf<S extends ServiceName, M extends MethodName<S>> = Methods<S>[Uncapitalize<M> &
  keyof Methods<S>] extends { input: infer I extends DescMessage }
  ? MessageInitShape<I>
  : never;

/** 呼び出す RPC と、JSON にした要求。 */
export interface Rpc {
  /** 失敗の文に出す名前（例: ClusterService/GetStatus）。 */
  name: string;
  path: string;
  body: JsonValue;
}

function rpcPath(service: string, method: string): string {
  return `/api/kaidoku.ui.v1.${service}/${method}`;
}

/**
 * service の method を request で呼ぶ要求。サーバーは知らない項目を黙って捨てるので、項目の名前を間違えても、呼ぶだけでは
 * 気づけない。型の検査で落ちるように、シナリオの API の呼び出しは、すべてこれで作る。
 */
export function rpc<S extends ServiceName, M extends MethodName<S>>(
  service: S,
  method: M,
  request?: RequestOf<S, M>,
): Rpc {
  const methods: Record<string, { input: DescMessage }> = services[service].method;
  const { input } = methods[method.charAt(0).toLowerCase() + method.slice(1)];
  return {
    name: `${service}/${method}`,
    path: rpcPath(service, method),
    body: toJson(input, create(input, request)),
  };
}

/** url（オリジンを含む）が、service の method の RPC の呼び出しか。 */
export function isCallOf<S extends ServiceName>(url: string, service: S, method: MethodName<S>): boolean {
  return new URL(url).pathname === rpcPath(service, method);
}

/** Connect のエラーの本文 body（JSON）の、エラーの種類（例: not_found）。エラーの本文でなければ undefined。 */
function errorCode(body: string): unknown {
  try {
    return (JSON.parse(body) as { code?: unknown }).code;
  } catch {
    return undefined;
  }
}

/**
 * 後始末の呼び出し call の応答（HTTP の状態 status と本文 body）が失敗なら、その説明。成功と、もう済んでいたことを表す
 * エラーの種類 done なら undefined。
 */
export function cleanUpProblem(call: Rpc, status: number, body: string, done: readonly string[]): string | undefined {
  if ((status >= 200 && status < 300) || done.some((code) => code === errorCode(body))) {
    return undefined;
  }
  return `後始末に失敗しました。${call.name} ${JSON.stringify(call.body)}: ${status} ${body}`;
}
