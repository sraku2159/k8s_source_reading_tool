import { create } from "@bufbuild/protobuf";
import { Code } from "@connectrpc/connect";
import {
  BreakpointLocationSchema,
  type Breakpoint,
  type BreakpointLocation,
  type BreakpointStopped,
} from "../../gen/ui/v1/ui_pb";
import {
  seeOriginal,
  domainErrorKind,
  originalError,
  failureNotice,
  type FailureNotice,
  type FailureReasons,
} from "../../api/failure";

/** 位置の指定を読んだ結果。 */
export type ParsedLocation = { ok: true; location: BreakpointLocation } | { ok: false; message: string };

/**
 * 位置の指定（「ファイル:行」か関数の名前）を読む。ファイルは .go で終わり、行は1以上。それ以外は関数の名前として
 * 読む（例: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment）。
 */
export function parseLocation(text: string): ParsedLocation {
  const t = text.trim();
  if (t === "") {
    return { ok: false, message: "関数の名前か「ファイル:行」を入れてください" };
  }
  const fileLine = /^(.+\.go):(\d+)$/.exec(t);
  if (fileLine) {
    const line = BigInt(fileLine[2] ?? "0");
    if (line <= 0n) {
      return { ok: false, message: "行は1以上にしてください" };
    }
    return { ok: true, location: create(BreakpointLocationSchema, { file: fileLine[1], line }) };
  }
  if (/\s/.test(t)) {
    return { ok: false, message: "関数の名前に空白は入りません。ファイルなら「ファイル:行」の形にしてください" };
  }
  return { ok: true, location: create(BreakpointLocationSchema, { function: t }) };
}

/** 位置の表示（ファイルと行があれば「ファイル:行」、なければ関数の名前）。 */
export function describeLocation(loc: BreakpointLocation | undefined): string {
  if (!loc) {
    return "";
  }
  return loc.file !== "" ? `${loc.file}:${loc.line.toString()}` : loc.function;
}

/** 止まったブレークポイントの位置の表示。止まった通知が届く前に外していたら、そう書く。 */
export function describeStopLocation(stop: BreakpointStopped, breakpoints: readonly Breakpoint[]): string {
  const bp = breakpoints.find((b) => b.id === stop.breakpointId);
  if (bp) {
    return describeLocation(bp.location);
  }
  return stop.breakpointId === "" ? "（外したブレークポイント）" : stop.breakpointId;
}

/**
 * 観測する箇所と同じ行に置いたときに出す文（本人の決めた案A）。その行では止まらないので、1行ずらしてもらう。
 * ブレークポイントは置いたままにする。
 */
export const noStopNotice = "この行には観測する箇所があるので止まりません。1行ずらしてください";

/** ブレークポイントが観測する箇所と重なっているときの通知。重なっていなければ undefined。 */
export function overlapNotice(bp: Breakpoint): string | undefined {
  return bp.overlaps.length === 0 ? undefined : `${noStopNotice}（観測する箇所: ${bp.overlaps.join(", ")}）`;
}

/** ブレークポイントの状態（Breakpoint.state）の表示。 */
export type BreakpointStateView = {
  /** 状態の名前。 */
  label: string;
  color: "neutral" | "success" | "danger";
  /** 状態の説明。準備中と失敗のときだけ。 */
  detail?: string;
};

/**
 * ブレークポイントを置けなかった理由の名前（Breakpoint.reason と、置いたときのエラーの種類の名前）ごとの、理由と直し方。
 */
const placeReasons: Readonly<Record<string, string>> = {
  "function-not-in-binary":
    "この関数が、動いているバイナリにありません。名前が違うか、このバージョンにないか、使われていないのでビルドで省かれた関数です。名前は、パッケージのパスから書きます（例: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment）",
  "file-not-in-binary":
    "このファイルが、動いているバイナリに入っていません。パスが違うか、このコンポーネントで使っていないファイルです",
  "line-not-in-binary":
    "この行に当たるコードが、動いているバイナリにありません。空行、コメント、宣言や閉じ括弧だけの行には置けないので、処理を書いた行に置いてください",
};

/** 置けなかった理由 reason の文（文の終わりの「。」は付けない）。知らない理由なら、元のエラーを見てもらう文を返す。 */
export function placeReasonText(reason: string): string {
  return Object.hasOwn(placeReasons, reason) ? placeReasons[reason] : seeOriginal;
}

/**
 * ブレークポイントの状態の表示を返す。state が空（状態を返さない古いバックエンド）なら undefined。
 * 準備中は、コンポーネントが起動したときに置くこと、失敗は置けなかった理由を説明に出す。失敗の元のエラー（bp.error）は含めない。
 */
export function breakpointStateView(bp: Breakpoint): BreakpointStateView | undefined {
  switch (bp.state) {
    case "pending":
      return {
        label: "準備中",
        color: "neutral",
        detail: `${bp.component} が動いていないので、まだ置いていません。起動したときに置きます`,
      };
    case "set":
      return { label: "設定済み", color: "success" };
    case "failed":
      return {
        label: "失敗",
        color: "danger",
        detail: `置けませんでした。${bp.error === "" ? "" : `${placeReasonText(bp.reason)}。`}次に ${bp.component} が起動したときか、「このゴールで読む」を押したときに、もう一度置きます`,
      };
    default:
      return undefined;
  }
}

/**
 * breakpoint-changed のイベントで届いた changed を一覧に入れる。同じ ID のものだけを置き換え、一覧にない ID は
 * 足さない（外したあとに届いたものを戻さないため）。変わらなければ同じ配列を返す。
 */
export function applyChangedBreakpoint(breakpoints: Breakpoint[], changed: Breakpoint): Breakpoint[] {
  const i = breakpoints.findIndex((b) => b.id === changed.id);
  if (i < 0) {
    return breakpoints;
  }
  return breakpoints.with(i, changed);
}

/** 置いた応答の placed を一覧に入れる。同じ ID のものがあれば置き換える。 */
function withPlaced(breakpoints: readonly Breakpoint[], placed: Breakpoint): Breakpoint[] {
  return breakpoints.some((b) => b.id === placed.id)
    ? breakpoints.map((b) => (b.id === placed.id ? placed : b))
    : [...breakpoints, placed];
}

/** 止まっているコンポーネントの集まり（コンポーネントの名前から止まった位置）。 */
export type Stops = ReadonlyMap<string, BreakpointStopped>;

/** 置いたブレークポイントの一覧の状態。 */
export type BreakpointList =
  { state: "loading" } | { state: "failed"; failure: FailureNotice } | { state: "loaded"; breakpoints: Breakpoint[] };

/**
 * 一覧のほかに届くこと。イベント（breakpoint-stopped、breakpoint-continued、breakpoint-changed）と、この画面で置いた（placed）、
 * 外した（cleared）ことの応答。
 */
export type BreakpointEvent =
  | { type: "placed"; breakpoint: Breakpoint }
  | { type: "cleared"; id: string }
  | { type: "stopped"; stop: BreakpointStopped }
  | { type: "continued"; component: string }
  | { type: "changed"; breakpoint: Breakpoint };

/** ブレークポイントの画面の状態。 */
export interface BreakpointsState {
  list: BreakpointList;
  stops: Stops;
  /** 一覧（ListBreakpoints）を頼んでから届いたイベント。応答を待っていなければ undefined。 */
  sinceAsked: readonly BreakpointEvent[] | undefined;
}

export type BreakpointsAction =
  | { type: "asked" }
  | { type: "loaded"; breakpoints: Breakpoint[]; stops: readonly BreakpointStopped[] }
  | { type: "failed"; failure: FailureNotice }
  | BreakpointEvent;

export const initialBreakpoints: BreakpointsState = {
  list: { state: "loading" },
  stops: new Map(),
  sinceAsked: undefined,
};

/**
 * ブレークポイントの一覧と止まっているコンポーネントを、一覧の読み込みとイベントから組み立てる。
 *
 * 一覧の応答は、そのときの全体で置き換える。ただし、応答は頼んだあとのどこかの時点のもので、イベントとは別の接続で届くので、
 * 先に届いたイベントより古いことがある。頼んでから届いたイベントを覚えておき、応答にもう一度重ねる。応答のほうが新しければ、
 * まだ届いていない続きのイベントが届いて、同じところに落ち着く。頼む前に届いていたイベントは、応答に必ず入っている（バックエンドは
 * 状態を変えてから配信する）。
 */
export function reduceBreakpoints(state: BreakpointsState, action: BreakpointsAction): BreakpointsState {
  switch (action.type) {
    case "asked":
      return { ...state, sinceAsked: [] };
    case "loaded":
      return (state.sinceAsked ?? []).reduce(applyEvent, {
        list: { state: "loaded", breakpoints: action.breakpoints },
        stops: new Map(action.stops.map((s) => [s.component, s])),
        sinceAsked: undefined,
      });
    case "failed":
      return { ...state, list: { state: "failed", failure: action.failure }, sinceAsked: undefined };
    default:
      return { ...applyEvent(state, action), sinceAsked: state.sinceAsked && [...state.sinceAsked, action] };
  }
}

/** 届いたイベント event を、一覧と止まっているコンポーネントに重ねる。 */
function applyEvent(state: BreakpointsState, event: BreakpointEvent): BreakpointsState {
  switch (event.type) {
    case "stopped":
      return { ...state, stops: new Map(state.stops).set(event.stop.component, event.stop) };
    case "continued":
      return { ...state, stops: new Map([...state.stops].filter(([component]) => component !== event.component)) };
    case "changed":
      return withList(state, (breakpoints) => applyChangedBreakpoint(breakpoints, event.breakpoint));
    case "placed":
      return withList(state, (breakpoints) => withPlaced(breakpoints, event.breakpoint));
    case "cleared":
      return withList(state, (breakpoints) => breakpoints.filter((b) => b.id !== event.id));
  }
}

/** 一覧を change で変える。まだ読めていなければ、そのまま返す。 */
function withList(state: BreakpointsState, change: (breakpoints: Breakpoint[]) => Breakpoint[]): BreakpointsState {
  const { list } = state;
  return list.state === "loaded" ? { ...state, list: { ...list, breakpoints: change(list.breakpoints) } } : state;
}

/** 止まっているコンポーネントを名前の順に並べる。 */
export function sortedStops(stops: Stops): BreakpointStopped[] {
  return [...stops.values()].sort((a, b) => a.component.localeCompare(b.component));
}

/** 止まっているコンポーネントを、止まった時刻の順に並べる。同じ時刻なら名前の順。 */
export function stopsInOrder(stops: Stops): BreakpointStopped[] {
  const nanos = ({ time }: BreakpointStopped) => (time ? time.seconds * 1_000_000_000n + BigInt(time.nanos) : 0n);
  return sortedStops(stops).sort((a, b) => Number(nanos(a) - nanos(b)));
}

/** 止まりを見分けるキー。同じコンポーネントでも、止まり直したらスタックを読み直す。 */
export function stopKey(stop: BreakpointStopped): string {
  return `${stop.component}\n${stop.goroutine.toString()}\n${stop.time?.seconds.toString() ?? ""}.${stop.time?.nanos ?? ""}`;
}

/** ブレークポイントの操作のエラーの種類ごとの説明。 */
const codeDescriptions: FailureReasons = {
  [Code.FailedPrecondition]:
    "コンポーネントが動いていないか、止まっていないか、ブレークポイントを使えない起動のしかたです（コンポーネントごとのコンテナを使っていないなど）",
  [Code.InvalidArgument]: "指定が正しくありません",
  [Code.NotFound]: "見つかりません。すでに外したか、コンポーネントが続きを実行したのかもしれません",
};

/** ブレークポイントやスタックを読むこと action（例: スタックの取得）に失敗したときの文。 */
export function describeBreakpointError(action: string, err: unknown): FailureNotice {
  return failureNotice(action, err, codeDescriptions);
}

/** ブレークポイントの操作 action（例: ブレークポイントを置くこと）に失敗したときの通知。元のエラーは、開いたときだけ見せる。 */
export function describeBreakpointFailure(action: string, err: unknown): FailureNotice {
  const kind = domainErrorKind(err);
  if (kind === "component-not-running") {
    return { text: `${action}に失敗しました。${notRunningReason}`, detail: "" };
  }
  if (kind !== undefined && Object.hasOwn(placeReasons, kind)) {
    return { text: `${action}に失敗しました。${placeReasons[kind]}。`, detail: originalError(err) };
  }
  return failureNotice(action, err, codeDescriptions);
}

/**
 * 動いていないコンポーネントに置けなかった理由と、置く方法。場所を覚えておけるのは、読んでいるゴールがあるときだけ
 * （docs/decisions/0031-goal-store.md）で、このエラーが返るのは、ないとき。
 */
const notRunningReason =
  "コンポーネントが動いていません。ゴールのページで「このゴールで読む」を押してから置くと、「準備中」として場所を覚えておき、起動したときに置きます";

/** プロセスが動いていないときの、プロセスの状態（ComponentState.process の値）。 */
const notRunningProcesses: readonly string[] = ["stopped", "failed"];

/**
 * コンポーネント component に置こうとしているときの、置く前の案内。process はプロセスの状態で、動いていないと分かるときだけ
 * 出す。全体図の状態（ComponentState.state）は、前のプロセスが動いたままのビルド中や、ビルドの失敗も表すので使わない。
 */
export function notRunningNotice(component: string, process: string | undefined): string | undefined {
  if (process === undefined || !notRunningProcesses.includes(process)) {
    return undefined;
  }
  return `${component} は動いていません。読んでいるゴールがあれば、「準備中」として場所を覚えておき、起動したときに置きます。なければ置けません。`;
}
