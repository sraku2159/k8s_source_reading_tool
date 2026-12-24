import { Code, ConnectError } from "@connectrpc/connect";
import { domainErrorKind, failureMessage } from "../../api/failure";
import type {
  ClusterProgress,
  ComponentState,
  FeatureGateSetting,
  FlagSetting,
  GetComponentSettingsResponse,
  KEP,
} from "../../gen/ui/v1/ui_pb";

/**
 * 画面で変えた値。flags は設定値の名前ごとの入力欄の文字列（空ならデフォルト値に戻す）、featureGates は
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

/** 設定値の入力欄に出す文字列。最後のビルドで指定した値、指定していなければ空（デフォルト値）。 */
export function flagText(flag: FlagSetting): string {
  return flag.value ?? "";
}

/** feature gate の今の指定。最後のビルドで指定した値、指定していなければ参照先でのデフォルト値。 */
export function gateEnabled(gate: FeatureGateSetting): boolean {
  return gate.enabled ?? gate.default;
}

/**
 * ビルドし直すときに渡す設定値を返す。RebuildComponent は前の指定を引き継がないので、最後のビルドで指定した
 * すべての値に、画面で変えた値を重ねる。設定値は入力欄を空にしたら指定から外し（デフォルト値に戻す）、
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
 * GetComponentSettings の誤りを、画面に出す文に直す。まだビルドしていない（failed_precondition）のは失敗ではなく、
 * 起動を待っている状態なので、何をすれば読めるかだけを出す。ただし tracefs がないなどの別の理由（domain の誤りの
 * 種類が載っているもの）は、ほかの誤りと同じ形で出す。
 */
export function settingsErrorMessage(err: unknown, component: string): string {
  if (ConnectError.from(err).code === Code.FailedPrecondition && domainErrorKind(err) === undefined) {
    return "クラスタを起動してビルドすると、設定値を読めます。起動中なのにこの表示になるときは、全体図に理由が出ています。";
  }
  return failureMessage("設定値の取得", err, {
    [Code.NotFound]: `${component} は定義にないコンポーネントです`,
  });
}

/** ビルドし直しの頼み方。withEdit は書き換えの版を重ねたか、record は起動を最初から記録するか。 */
export interface RebuildRequestKind {
  withEdit?: boolean;
  record?: boolean;
}

/** RebuildComponent の誤りを、画面に出す文に直す。 */
export function rebuildErrorMessage(
  err: unknown,
  { withEdit = false, record = false }: RebuildRequestKind = {},
): string {
  return failureMessage("ビルドし直し", err, {
    [Code.Aborted]: "別の操作が進行中です。終わってから、もう一度ビルドしてください",
    [Code.AlreadyExists]:
      "別のトレースを記録しています。その記録を終えるか、「起動を最初から記録する」を外してから、もう一度ビルドしてください",
    [Code.FailedPrecondition]: notReadyReason(withEdit, record),
  });
}

/** ビルドし直す準備がないときの文。サーバーは理由の種類を分けないので、頼み方から考えられるものを並べる。 */
function notReadyReason(withEdit: boolean, record: boolean): string {
  if (withEdit && record) {
    return "まだビルドしていないか、書き換えの版を置く場所がないか、トレースを記録する準備がありません";
  }
  if (withEdit) {
    return "まだビルドしていないか、書き換えの版を置く場所がありません";
  }
  if (record) {
    return "まだビルドしていないか、トレースを記録する準備がありません";
  }
  return "まだビルドしていません。クラスタを起動してから、ビルドし直してください";
}

/** ビルドし直しの終わり。成功したか、失敗した理由。 */
export type RebuildEnd = { ok: true } | { ok: false; error: string };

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

/** states の中の、component に今重ねている書き換えの版の ID。重ねていない、または状態がなければ空。 */
export function currentEdit(states: readonly ComponentState[], component: string): string {
  return states.find((s) => s.component === component)?.edit ?? "";
}

/** 今の書き換えの版を読めなかったときに画面に出す文。 */
export function currentEditErrorMessage(err: unknown): string {
  return failureMessage("今の書き換えの版の読み込み", err);
}
