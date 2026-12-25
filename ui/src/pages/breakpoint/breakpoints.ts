import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  BreakpointLocationSchema,
  type Breakpoint,
  type BreakpointLocation,
  type BreakpointStopped,
} from "../../gen/ui/v1/ui_pb";
import {
  domainErrorKind,
  failureMessage,
  failureNotice,
  seeOriginal,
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

/** ブレークポイントが観測する箇所と重なっているときの知らせ。重なっていなければ undefined。 */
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
 * ブレークポイントを置けなかった理由の名前（Breakpoint.reason と、置いたときの誤りの種類の名前）ごとの、理由と直し方。
 */
const placeReasons: Readonly<Record<string, string>> = {
  "function-not-in-binary":
    "この関数が、動いているバイナリにありません。名前が違うか、このバージョンにないか、使われていないのでビルドで省かれた関数です。名前は、パッケージのパスから書きます（例: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment）",
  "file-not-in-binary":
    "このファイルが、動いているバイナリに入っていません。パスが違うか、このコンポーネントで使っていないファイルです",
  "line-not-in-binary":
    "この行に当たるコードが、動いているバイナリにありません。空行やコメント、宣言だけの行には置けないので、処理を書いた行に置いてください",
};

/** 置けなかった理由 reason の文（文の終わりの「。」は付けない）。知らない理由なら、元の誤りを見てもらう文を返す。 */
export function placeReasonText(reason: string): string {
  return Object.hasOwn(placeReasons, reason) ? placeReasons[reason] : seeOriginal;
}

/**
 * ブレークポイントの状態の表示を返す。state が空（状態を返さない古いバックエンド）なら undefined。
 * 準備中は、コンポーネントが起動したときに置くこと、失敗は置けなかった理由を説明に出す。失敗の元の誤り（bp.error）は含めない。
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

/** 止まっているコンポーネントの集まり（コンポーネントの名前から止まった位置）。 */
export type Stops = ReadonlyMap<string, BreakpointStopped>;

export type StopsAction =
  | { type: "loaded"; stops: readonly BreakpointStopped[] }
  | { type: "stopped"; stop: BreakpointStopped }
  | { type: "continued"; component: string };

/**
 * 止まっているコンポーネントを、一覧の読み込みと breakpoint-stopped / breakpoint-continued のイベントから組み立てる。
 * 読み込みは、そのときの全体で置き換える。
 */
export function reduceStops(state: Stops, action: StopsAction): Stops {
  switch (action.type) {
    case "loaded":
      return new Map(action.stops.map((s) => [s.component, s]));
    case "stopped": {
      const next = new Map(state);
      next.set(action.stop.component, action.stop);
      return next;
    }
    case "continued": {
      if (!state.has(action.component)) {
        return state;
      }
      const next = new Map(state);
      next.delete(action.component);
      return next;
    }
  }
}

/** 止まっているコンポーネントを名前の順に並べる。 */
export function sortedStops(stops: Stops): BreakpointStopped[] {
  return [...stops.values()].sort((a, b) => a.component.localeCompare(b.component));
}

/** 止まりを見分けるキー。同じコンポーネントでも、止まり直したらスタックを読み直す。 */
export function stopKey(stop: BreakpointStopped): string {
  return `${stop.component}\n${stop.goroutine.toString()}\n${stop.time?.seconds.toString() ?? ""}.${stop.time?.nanos ?? ""}`;
}

/** ブレークポイントの操作の誤りの種類ごとの説明。 */
const codeDescriptions: FailureReasons = {
  [Code.FailedPrecondition]:
    "コンポーネントが動いていないか、止まっていないか、ブレークポイントを使えない起動のしかたです（コンポーネントごとのコンテナを使っていないなど）",
  [Code.InvalidArgument]: "指定が正しくありません",
  [Code.NotFound]: "見つかりません。すでに外したか、コンポーネントが続きを実行したのかもしれません",
};

/** ブレークポイントやスタックを読むこと action（例: スタックの取得）に失敗したときの文。 */
export function describeBreakpointError(action: string, err: unknown): string {
  return failureMessage(action, err, codeDescriptions);
}

/** ブレークポイントの操作 action（例: ブレークポイントを置くこと）に失敗したときの知らせ。元の誤りは、開いたときだけ見せる。 */
export function describeBreakpointFailure(action: string, err: unknown): FailureNotice {
  const kind = domainErrorKind(err);
  if (kind === "component-not-running") {
    return { text: `${action}に失敗しました。${notRunningReason}`, detail: "" };
  }
  if (kind !== undefined && Object.hasOwn(placeReasons, kind)) {
    return { text: `${action}に失敗しました。${placeReasons[kind]}。`, detail: ConnectError.from(err).rawMessage };
  }
  return failureNotice(action, err, codeDescriptions);
}

/**
 * 動いていないコンポーネントに置けなかった理由と、置く方法。場所を覚えておけるのは、読んでいるゴールがあるときだけ
 * （docs/decisions/0031-goal-store.md）で、この誤りが返るのは、ないとき。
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
