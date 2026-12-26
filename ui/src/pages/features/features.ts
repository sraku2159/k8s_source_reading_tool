import type { ColorRole } from "../../ui/tokens";
import { componentPagePath } from "../component/componentPageLinks";

/*
 * 使える機能の一覧（docs/decisions/0036-dynamic-capabilities.md の「画面に出す一覧」、#844）の、値から文を作る関数。
 * 使えるかはバックエンドが決め、ここでは表示名と理由の文だけを作る。
 */

/** 成り立たなかった条件と、その事実（api/ui/v1 の MissingFact）。 */
export interface MissingFactLike {
  fact: string;
  op: string;
  value: string;
  state: string;
  actual: string;
}

/** 1つの機能を使えるか（api/ui/v1 の FeatureStatus）。 */
export interface FeatureStatusLike {
  feature: string;
  state: string;
  candidate: string;
  description: string;
  nonDefault: readonly string[];
  missing: readonly MissingFactLike[];
}

/** 機能の表示名と、何をする機能か。to は、その機能を使うページ。ページがなければ書かない。 */
interface FeatureInfo {
  label: string;
  about: string;
  to?: (component: string) => string;
}

const featureInfos: Readonly<Record<string, FeatureInfo>> = {
  build: {
    label: "ビルド",
    about: "デバッグ情報を残して、ソースからビルドします。",
    to: (c) => `${componentPagePath(c, "logs")}?kind=build`,
  },
  start: {
    label: "起動",
    about: "定義に書いた起動オプションを渡して起動します。",
    to: (c) => componentPagePath(c, "logs"),
  },
  ready: { label: "準備の確認", about: "起動したあと、準備ができたかを、URL にアクセスして確かめます。" },
  probes: {
    label: "観測する箇所",
    about: "トレースのために、関数の入口や行で値を記録します。",
    to: (c) => componentPagePath(c, "probes"),
  },
  delve: { label: "Delve", about: "ブレークポイントで止めて、値を見ます。", to: () => "/breakpoints" },
  definitions: {
    label: "定義を読む",
    about: "ソースコードで、定義、実装、呼び出し元へ移ります。",
    to: (c) => componentPagePath(c, "code"),
  },
  usage: { label: "使い方", about: "説明パネルに、公式ドキュメントのページを出します。" },
  submit: { label: "送信", about: "画面から YAML を送ります。受け取るのは kube-apiserver です。", to: () => "/submit" },
};

/** 機能の表示名と説明。知らない機能は、名前をそのまま出す。 */
export function featureInfo(feature: string): FeatureInfo {
  return featureInfos[feature] ?? { label: feature, about: "" };
}

/** 状態の表示名と、色の役割。 */
export interface FeatureStateInfo {
  label: string;
  color: ColorRole;
}

const stateInfos: Readonly<Record<string, FeatureStateInfo>> = {
  usable: { label: "使える", color: "success" },
  "usable-non-default": { label: "デフォルトでない設定で使える", color: "warning" },
  unusable: { label: "使えない", color: "danger" },
  undetermined: { label: "まだ分からない", color: "neutral" },
  "not-applicable": { label: "対象外", color: "neutral" },
};

/** 使えるが、足りないものがあるとき（置けなかった観測する箇所など）の表示。 */
const partlyUsable: FeatureStateInfo = { label: "一部だけ使える", color: "warning" };

/** 機能の状態の表示。知らない状態は、名前をそのまま出す。 */
export function featureStateInfo(status: Pick<FeatureStatusLike, "state" | "missing">): FeatureStateInfo {
  if (status.state === "usable" && status.missing.length > 0) {
    return partlyUsable;
  }
  return stateInfos[status.state] ?? { label: status.state, color: "neutral" };
}

/** 事実の種類ごとの呼び方。key は事実の名前の「:」の前、subject は後ろ。 */
const factNames: Readonly<Record<string, (subject: string) => string>> = {
  flag: (s) => `起動オプション ${s}`,
  help: () => "--help の出力",
  "flag-default": (s) => `起動オプション ${s} のデフォルトの値`,
  go: () => "ビルドに使った Go のバージョン",
  "dwarf-type": (s) => `デバッグ情報の型 ${s}`,
  "dwarf-field": (s) => `デバッグ情報のフィールド ${s}`,
  api: (s) => `クラスタの API ${s}`,
  openapi: (s) =>
    s === "swagger.json" ? "クラスタの OpenAPI v2（/swagger.json）" : `クラスタの OpenAPI ${s}（/openapi/${s}）`,
  file: (s) => `ソースの ${s}`,
  links: (s) => `ソースのシンボリックリンク ${s}`,
  "import-path": () => "ソースの import パス",
  kube: () => "ソースに書かれた Kubernetes のバージョン",
  probes: (s) => (s === "unplaced" ? "ソースに置けない観測する箇所" : "ソースに置ける観測する箇所"),
};

/** 事実の名前（例: file:server/go.mod）を、画面に出す言葉にする。 */
export function factName(fact: string): string {
  const colon = fact.indexOf(":");
  const kind = colon < 0 ? fact : fact.slice(0, colon);
  const subject = colon < 0 ? "" : fact.slice(colon + 1);
  return Object.hasOwn(factNames, kind) ? (factNames[kind]?.(subject) ?? fact) : fact;
}

/** 今の goroutine の項目の事実（dwarf-field:runtime.g#<項目>）なら、項目の名前。ほかの事実なら undefined。 */
function goroutineField(fact: string): string | undefined {
  return /^dwarf-field:runtime\.g#(.+)$/.exec(fact)?.[1];
}

/** 値を読む項目の事実 fact がバイナリになかったことの文（domain.MissingValue.Fact）。 */
export function absentGoroutineField(fact: string): string {
  const field = goroutineField(fact);
  return field === undefined
    ? `ビルドしたバイナリに、${factName(fact)} がありません。`
    : `ビルドに使った Go の runtime.g（goroutine の情報を持つ型）に、${field} がありません。`;
}

/** 条件の値の Go のバージョン。1.12beta0 は Go 1.12 の最初のものを指す書き方なので、1.12 と出す。 */
const goVersion = (value: string) => value.replace(/beta0$/, "");

/** 名前 name のあとに助詞などを続ける。英数字で終わる名前では、読みやすいように空白を入れる。 */
const follow = (name: string, rest: string) => (/[!-~]$/.test(name) ? `${name} ${rest}` : `${name}${rest}`);

/** 何が要るかの文（例: ビルドに使った Go のバージョンが 1.25 以上であること）。 */
function requirement({ fact, op, value }: MissingFactLike): string {
  const name = factName(fact);
  switch (op) {
    case "present":
      return follow(name, "があること");
    case "absent":
      return follow(name, "がないこと");
    case "equals":
      return follow(name, `が「${value}」であること`);
    case "contains":
      return follow(name, `に「${value.trim()}」があること`);
    case "matches":
      return follow(name, `が正規表現 ${value} に合うこと`);
    case "go-at-least":
      return follow(name, `が ${goVersion(value)} 以上であること`);
    case "go-below":
      return follow(name, `が ${goVersion(value)} より古いこと`);
    default:
      return `${name} ${op} ${value}`.trim();
  }
}

/** 事実がどうだったかの文。 */
function finding({ fact, state, actual }: MissingFactLike): string {
  switch (state) {
    case "absent":
      if (goroutineField(fact) !== undefined) {
        return `${absentGoroutineField(fact)}この値を取り出さずに記録します。`;
      }
      return fact.startsWith("flag") ? "--help にありません（非推奨で出ないだけのこともあります）" : "ありません";
    case "present":
      return actual ? `いまは ${actual} です` : "合うものがありません";
    default:
      return "調べていません";
  }
}

/** 足りない事実1つか、同じ理由で調べられなかった事実のまとまり。 */
export interface MissingReason {
  /** 要るもの。まとめたときは複数。 */
  needs: string[];
  /** いまどうなっているか。 */
  now: string;
}

/**
 * 足りない事実を、理由の並びにする。同じ理由で調べられなかった事実（まだビルドしていないときの起動オプションなど）は
 * 1つにまとめ、最初に出てきた所に置く。
 */
export function missingReasons(missing: readonly MissingFactLike[]): MissingReason[] {
  const out: MissingReason[] = [];
  const unknown = new Map<string, MissingReason>();
  for (const m of missing) {
    if (m.fact === "probes:unplaced" && m.state === "present") {
      out.push({ needs: [`${factName(m.fact)}がないこと`], now: `置けない箇所: ${m.actual.split(" ").join("、")}` });
      continue;
    }
    if (m.state !== "unknown") {
      out.push({ needs: [requirement(m)], now: finding(m) });
      continue;
    }
    const known = unknown.get(m.actual);
    if (known) {
      known.needs.push(requirement(m));
      continue;
    }
    const reason = { needs: [requirement(m)], now: `調べられませんでした: ${m.actual}` };
    unknown.set(m.actual, reason);
    out.push(reason);
  }
  return out;
}

/** 外の定義を読み直した結果を比べるのに使うもの（api/ui/v1 の DefinitionReport の一部）。 */
export interface DefinitionFilesLike {
  kinds: readonly { files: readonly { path: string; sha256: string }[]; errors: readonly unknown[] }[];
  unused: readonly unknown[];
}

/** 外の定義を読み直した前と後の違いの文。 */
export function describeReload(before: DefinitionFilesLike, after: DefinitionFilesLike): string {
  const files = (r: DefinitionFilesLike) => new Map(r.kinds.flatMap((k) => k.files.map((f) => [f.path, f.sha256])));
  const [old, now] = [files(before), files(after)];
  const changes = [
    { label: "中身が変わったファイル", paths: [...now.keys()].filter((p) => old.has(p) && old.get(p) !== now.get(p)) },
    { label: "増えたファイル", paths: [...now.keys()].filter((p) => !old.has(p)) },
    { label: "なくなったファイル", paths: [...old.keys()].filter((p) => !now.has(p)) },
  ].filter(({ paths }) => paths.length > 0);
  const errors = after.kinds.flatMap((k) => k.errors).length + after.unused.length;
  const changed =
    changes.length > 0
      ? `${changes.map(({ label, paths }) => `${label}: ${paths.join("、")}`).join("。")}。`
      : `使っているファイル（${now.size} 件）は、前に読んだときと同じです。`;
  return `${changed}${errors > 0 ? `使えない定義が ${errors} 件あります。理由は下に出ます。` : ""}`;
}

/** 外の定義のエラー（api/ui/v1 の DefinitionError）。 */
export interface DefinitionErrorLike {
  kind: string;
  file: string;
  field: string;
  reason: string;
}

/** 外の定義のエラーの場所。分かる所だけをつなぐ（例: sources/a.yaml の sources[0].nme）。 */
export function definitionErrorPlace({ kind, file, field }: Omit<DefinitionErrorLike, "reason">): string {
  return [file || kind, field].filter((s) => s !== "").join(" の ") || "定義のディレクトリ";
}
