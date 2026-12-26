import { Code, ConnectError } from "@connectrpc/connect";
import { seeOriginal, domainErrorKind, plainNotice, failureNotice, type FailureNotice } from "../../api/failure";
import { isUnfinishedStop } from "../overview/unfinishedStops";
import type {
  ClusterProgress,
  ComponentState,
  FeatureGateSetting,
  FlagSetting,
  GetComponentSettingsResponse,
  KEP,
} from "../../gen/ui/v1/ui_pb";

/**
 * 画面で変えた値。flags は設定値の名前ごとの入力フィールドの文字列（空ならデフォルト値に戻す）、featureGates は
 * feature gate の名前ごとの有効かどうか。変えていないものは持たない。
 */
export interface Edits {
  flags: Readonly<Record<string, string>>;
  featureGates: Readonly<Record<string, boolean>>;
}

export const noEdits: Edits = { flags: {}, featureGates: {} };

/** RebuildComponent に渡す設定値（common.v1.Settings の形）。 */
export interface SettingsInput {
  flags: Record<string, string>;
  featureGates: Record<string, boolean>;
}

/** 設定値の入力フィールドに出す文字列。最後のビルドで指定した値、指定していなければ空（デフォルト値）。 */
export function flagText(flag: FlagSetting): string {
  return flag.value ?? "";
}

/** feature gate の今の指定。最後のビルドで指定した値、指定していなければ参照先でのデフォルト値。 */
export function gateEnabled(gate: FeatureGateSetting): boolean {
  return gate.enabled ?? gate.default;
}

/**
 * ビルドし直すときに渡す設定値を返す。RebuildComponent は前の指定を引き継がないので、最後のビルドで指定した
 * すべての値に、画面で変えた値を重ねる。設定値は入力フィールドを空にしたら指定から外し（デフォルト値に戻す）、
 * feature gate はデフォルト値と同じにしたら指定から外す。
 */
export function mergeSettings(res: GetComponentSettingsResponse, edits: Edits): SettingsInput {
  const flags: Record<string, string> = {};
  for (const f of res.flags) {
    const edited = Object.hasOwn(edits.flags, f.name);
    const text = edited ? edits.flags[f.name] : f.value;
    if (text === undefined || (edited && text === "")) {
      continue;
    }
    flags[f.name] = text;
  }
  const featureGates: Record<string, boolean> = {};
  for (const g of res.featureGates) {
    if (Object.hasOwn(edits.featureGates, g.name)) {
      const enabled = edits.featureGates[g.name];
      if (enabled !== g.default) {
        featureGates[g.name] = enabled;
      }
      continue;
    }
    if (g.enabled !== undefined) {
      featureGates[g.name] = g.enabled;
    }
  }
  return { flags, featureGates };
}

/**
 * 取り直した設定値で、もう反映された変更（今の指定と同じになったもの）と、一覧にない名前の変更を除いた
 * 変更を返す。ビルドし直しが失敗したときは、変更が残る。
 */
export function pruneEdits(res: GetComponentSettingsResponse, edits: Edits): Edits {
  const flags: Record<string, string> = {};
  for (const f of res.flags) {
    if (Object.hasOwn(edits.flags, f.name) && edits.flags[f.name] !== flagText(f)) {
      flags[f.name] = edits.flags[f.name];
    }
  }
  const featureGates: Record<string, boolean> = {};
  for (const g of res.featureGates) {
    if (Object.hasOwn(edits.featureGates, g.name) && edits.featureGates[g.name] !== gateEnabled(g)) {
      featureGates[g.name] = edits.featureGates[g.name];
    }
  }
  return { flags, featureGates };
}

/** 変更の数（今の指定と違うものだけを数える）。 */
export function countEdits(res: GetComponentSettingsResponse, edits: Edits): number {
  const pruned = pruneEdits(res, edits);
  return Object.keys(pruned.flags).length + Object.keys(pruned.featureGates).length;
}

/**
 * 起動時に読んだ値が、最後のビルドで指定した値（指定していなければデフォルト値）と違うか。違えば、指定が
 * まだ反映されていない。起動時に読んだ値が分からなければ false。
 */
export function flagPending(flag: FlagSetting): boolean {
  return flag.loaded !== undefined && flag.loaded !== (flag.value ?? flag.default);
}

/** feature gate の起動時に読んだ値が、今の指定と違うか。分からなければ false。 */
export function gatePending(gate: FeatureGateSetting): boolean {
  return gate.loaded !== undefined && gate.loaded !== gateEnabled(gate);
}

/** 見出し（--help のセクション）ごとに、並びを保ったまま続く設定値をまとめる。 */
export function groupBySection(flags: readonly FlagSetting[]): { section: string; flags: FlagSetting[] }[] {
  const groups: { section: string; flags: FlagSetting[] }[] = [];
  for (const f of flags) {
    const last = groups.at(-1);
    if (last && last.section === f.section) {
      last.flags.push(f);
    } else {
      groups.push({ section: f.section, flags: [f] });
    }
  }
  return groups;
}

/** KEP のリンクに出す名前。題名がなければ番号。 */
export function kepLabel(kep: KEP): string {
  return kep.title || `KEP-${kep.number}`;
}

/** 有効かどうかの表示名。 */
export function enabledLabel(enabled: boolean): string {
  return enabled ? "有効" : "無効";
}

/**
 * GetComponentSettings のエラーを、画面に出す文に直す。まだビルドしていない（failed_precondition）のは失敗ではなく、
 * 起動を待っている状態なので、何をすれば読めるかだけを出す。ただし tracefs がないなどの別の理由（domain のエラーの
 * 種類が載っているもの）は、ほかのエラーと同じ形で出す。
 */
export function settingsNotice(err: unknown, component: string): FailureNotice {
  if (ConnectError.from(err).code === Code.FailedPrecondition && domainErrorKind(err) === undefined) {
    return plainNotice(
      "クラスタを起動してビルドすると、設定値を読めます。起動中なのにこの表示になるときは、全体図に理由が出ています。",
    );
  }
  return failureNotice("設定値の取得", err, {
    [Code.NotFound]: `${component} は定義にないコンポーネントです`,
  });
}

/** ビルドし直しの頼み方。withEdit は書き換えのバージョンを重ねたか、record は起動を最初から記録するか。 */
export interface RebuildRequestKind {
  withEdit?: boolean;
  record?: boolean;
}

/** RebuildComponent のエラーを、画面に出す文に直す。 */
export function rebuildNotice(
  err: unknown,
  { withEdit = false, record = false }: RebuildRequestKind = {},
): FailureNotice {
  return failureNotice("ビルドし直し", err, {
    [Code.Aborted]: "別の操作が進行中です。終わってから、もう一度ビルドしてください",
    [Code.AlreadyExists]:
      "別のトレースを記録しています。その記録を終えるか、「起動を最初から記録する」を外してから、もう一度ビルドしてください",
    [Code.FailedPrecondition]: notReadyReason(withEdit, record),
  });
}

/** ビルドし直す準備がないときの文。サーバーは理由の種類を分けないので、頼み方から考えられるものを並べる。 */
function notReadyReason(withEdit: boolean, record: boolean): string {
  if (withEdit && record) {
    return "まだビルドしていないか、書き換えのバージョンを置く場所がないか、トレースを記録する準備がありません";
  }
  if (withEdit) {
    return "まだビルドしていないか、書き換えのバージョンを置く場所がありません";
  }
  if (record) {
    return "まだビルドしていないか、トレースを記録する準備がありません";
  }
  return "まだビルドしていません。クラスタを起動してから、ビルドし直してください";
}

/** ビルドし直しの終わり。成功したか、失敗した理由。 */
export type RebuildEnd = { ok: true } | { ok: false; error: string };

/** ビルドし直しの手順のうち、失敗したもの。ビルドか、ビルドのあとの起動。 */
export type RebuildStep = "build" | "start";

/** 手順の進み具合 p が、component のビルドか起動の失敗なら、その手順を返す。ほかなら undefined。 */
export function failedRebuildStep(p: ClusterProgress, component: string): RebuildStep | undefined {
  const failed = p.status === "failed" && p.target === component;
  return failed && (p.step === "build" || p.step === "start") ? p.step : undefined;
}

/** ビルドし直しに失敗した原因の出し方。build はビルドのログ、start はプロセスの失敗、stop は止め終えられない前のプロセス。 */
export type RebuildCause = "build" | "start" | "stop";

/**
 * 失敗した手順 step と、コンポーネントの今の状態 state から、原因をどこで読めるかを返す。状態に失敗が残っていなければ undefined
 * （ビルドの前の用意や、起動の前の後片付けで失敗したときなど。元のエラーだけが手がかりになる）。
 */
export function rebuildCause(
  step: RebuildStep | undefined,
  state: Pick<ComponentState, "buildError" | "failure" | "process" | "reason"> | undefined,
): RebuildCause | undefined {
  if (state === undefined) {
    return undefined;
  }
  if (step === "build") {
    return state.buildError === "" ? undefined : "build";
  }
  if (step === "start") {
    return isUnfinishedStop(state) ? "stop" : state.failure ? "start" : undefined;
  }
  return undefined;
}

/** ビルドし直しに失敗したときに画面に出す文。step は失敗した手順で、分からなければ undefined。 */
export function rebuildFailureText(step: RebuildStep | undefined): string {
  switch (step) {
    case "build":
      return "ビルドに失敗しました。起動はし直していません。";
    case "start":
      return "ビルドは終わりましたが、起動し直せませんでした。渡した設定値と書き換えは、最後のビルドの指定として残っています。直してから、もう一度ビルドし直してください。";
    case undefined:
      return `ビルドし直しに失敗しました。${seeOriginal}。`;
  }
}

/**
 * 手順の進み具合 p が、component のビルドし直しの終わりならその結果を、そうでなければ undefined を返す。
 * ビルドし直しは、component の起動の手順（start）が成功したら終わり、ビルドし直しの手順（rebuild）が失敗したら
 * 失敗で終わる（rebuild の失敗は対象を持たないので、どのコンポーネントのものでも終わりとみなす。ビルドし直しは
 * 1つずつしか進まない）。
 */
export function rebuildEnd(p: ClusterProgress, component: string): RebuildEnd | undefined {
  if (p.step === "start" && p.target === component && p.status === "succeeded") {
    return { ok: true };
  }
  if (p.step === "rebuild" && p.status === "failed") {
    return { ok: false, error: p.error };
  }
  return undefined;
}

/** states の中の、component に今重ねている書き換えのバージョンの ID。重ねていない、または状態がなければ空。 */
export function currentEdit(states: readonly ComponentState[], component: string): string {
  return states.find((s) => s.component === component)?.edit ?? "";
}

/** 今の書き換えのバージョンを読めなかったときに画面に出す文。 */
export function currentEditNotice(err: unknown): FailureNotice {
  return failureNotice("今の書き換えのバージョンの読み込み", err);
}
