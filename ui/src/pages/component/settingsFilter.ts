import type { FeatureGateSetting, FlagSetting } from "../../gen/ui/v1/ui_pb";
import { flagPending, gatePending, type Edits } from "./settings";
import { kepName } from "../source/lineDetailLabels";
import { matchesQuery } from "./textQuery";

/** 設定値と feature gate の表の絞り込み。 */
export interface SettingsFilter {
  /** 名前と説明に対する部分一致の文字列（大文字と小文字は区別しない）。空なら文字列では絞り込まない。 */
  readonly query: string;
  /** デフォルトから変えたものだけを出すか。 */
  readonly changedOnly: boolean;
}

/** 開いたときの絞り込み。デフォルトから変えたものだけを出す。 */
export const initialFilter: SettingsFilter = { query: "", changedOnly: true };

/** 絞り込んだ結果。shown は出すもの（並びは元のまま）、total は絞り込む前の数。 */
export interface Filtered<T> {
  readonly shown: readonly T[];
  readonly total: number;
}

/**
 * 設定値が、デフォルトから変えたものとして出す対象か。最後のビルドで指定したもの（デフォルト値と同じ値でも、起動オプション
 * として渡し続けるので含める）、画面で変えているもの（入力の途中で行が消えないように、変えた値がデフォルト値と同じでも
 * 含める）、起動時に読んだ値が指定と違うもの（まだ反映されていないもの）を対象にする。
 */
export function flagChanged(flag: FlagSetting, edits: Edits): boolean {
  return Object.hasOwn(edits.flags, flag.name) || flag.value !== undefined || flagPending(flag);
}

/**
 * feature gate が、デフォルトから変えたものとして出す対象か。最後のビルドでデフォルト値と違う値を指定した
 * もの、画面で変えているもの、起動時に読んだ値が指定と違うものを対象にする。
 */
export function gateChanged(gate: FeatureGateSetting, edits: Edits): boolean {
  return (
    Object.hasOwn(edits.featureGates, gate.name) ||
    (gate.enabled !== undefined && gate.enabled !== gate.default) ||
    gatePending(gate)
  );
}

/** items を filter で絞り込む。changed はデフォルトから変えたものか、texts は query と比べる文字列を返す。 */
export function filterItems<T>(
  items: readonly T[],
  filter: SettingsFilter,
  changed: (item: T) => boolean,
  texts: (item: T) => readonly string[],
): Filtered<T> {
  const shown = items.filter(
    (item) => (!filter.changedOnly || changed(item)) && matchesQuery(filter.query, texts(item)),
  );
  return { shown, total: items.length };
}

/** 設定値を絞り込む。名前（--name の形）と説明を query と比べる。 */
export function filterFlags(
  flags: readonly FlagSetting[],
  edits: Edits,
  filter: SettingsFilter,
): Filtered<FlagSetting> {
  return filterItems(
    flags,
    filter,
    (f) => flagChanged(f, edits),
    (f) => [`--${f.name}`, f.description],
  );
}

/**
 * feature gate を絞り込む。feature gate には説明がないので、名前と、KEP の番号（KEP-3973 の形）と題名を query と比べる。
 * 題名は Kubernetes のソースになく、いまの取得元は返さない。
 */
export function filterGates(
  gates: readonly FeatureGateSetting[],
  edits: Edits,
  filter: SettingsFilter,
): Filtered<FeatureGateSetting> {
  return filterItems(
    gates,
    filter,
    (g) => gateChanged(g, edits),
    (g) => [g.name, g.kep ? kepName(g.kep) : ""],
  );
}

/**
 * 絞り込んだ結果が0件のときの理由。none-changed は文字列で絞り込んでおらず、デフォルトから変えたものがないこと、
 * no-match-changed は変えたものの中に query に合うものがないこと、no-match は全体の中に合うものがないこと。
 * 0件でなければ undefined。
 */
export type EmptyReason = "none-changed" | "no-match-changed" | "no-match";

export function emptyReason(filtered: Filtered<unknown>, filter: SettingsFilter): EmptyReason | undefined {
  if (filtered.shown.length > 0 || filtered.total === 0) {
    return undefined;
  }
  if (!filter.changedOnly) {
    return "no-match";
  }
  return filter.query.trim() === "" ? "none-changed" : "no-match-changed";
}
