import type { Settings } from "../../gen/common/v1/common_pb";
import { endingLines } from "./causeLines";

/** 設定のページで変えた起動オプションか feature gate 1つ。 */
interface ChangedOption {
  /** 起動オプションの名前（"--" を付けない）か、feature gate の名前。 */
  name: string;
  value: string;
  /** 画面に出す書き方（例: --proxy-mode=nftables、feature gate の A=true）。 */
  label: string;
  kind: "flag" | "gate";
}

/**
 * 変えた起動オプション option と、プロセスを終わらせたエラーと見られるログの行 line の関係。
 *   - refused: 行が、option を名前で挙げて、受け取れないと書いている。
 *   - mentioned: 行に option の名前か、受け取れなかった値として同じ値か、option の値のパスやアドレスがあるだけで、option が原因とは決められない。
 */
export interface OptionError<Line> {
  option: string;
  relation: "refused" | "mentioned";
  line: Line;
}

/**
 * 変えた設定値 settings のうち、最後に起動したプロセスを終わらせたエラーの行に出てくるものを、行と一緒に返す。1つの起動オプションに
 * つき1行で、受け取れないと書いた行を先に選ぶ。lines は実行のログ。
 */
export function optionErrors<Line extends { text: string }>(
  settings: Pick<Settings, "flags" | "featureGates"> | undefined,
  lines: readonly Line[],
): OptionError<Line>[] {
  const ending = endingLines(lines);
  return changedList(settings).flatMap((option): OptionError<Line>[] => {
    const find = (matches: (text: string) => boolean) => ending.find(({ text }) => matches(unescapeQuotes(text)));
    const refused = find((text) => refuses(option, text));
    if (refused) {
      return [{ option: option.label, relation: "refused", line: refused }];
    }
    const mentioned = find((text) => mentions(option, text));
    return mentioned ? [{ option: option.label, relation: "mentioned", line: mentioned }] : [];
  });
}

function changedList(settings: Pick<Settings, "flags" | "featureGates"> | undefined): ChangedOption[] {
  return [
    ...Object.entries(settings?.flags ?? {}).map(([name, value]): ChangedOption => ({
      name,
      value,
      label: `--${name}=${value}`,
      kind: "flag",
    })),
    ...Object.entries(settings?.featureGates ?? {}).map(([name, on]): ChangedOption => ({
      name,
      value: String(on),
      label: `feature gate の ${name}=${on}`,
      kind: "gate",
    })),
  ].toSorted((a, b) => (a.label < b.label ? -1 : a.label > b.label ? 1 : 0));
}

/** klog の err="..." の中では、引用符の前に \ が付く。 */
function unescapeQuotes(text: string): string {
  return text.replaceAll('\\"', '"');
}

function escapeRegExp(text: string): string {
  return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/** 名前のあとに、名前の続きになる文字がないこと。 */
const nameEnd = "(?![\\w-])";

/** text が、option を名前で挙げて、受け取れないと書いているか。 */
function refuses(option: ChangedOption, text: string): boolean {
  const name = escapeRegExp(option.name);
  if (option.kind === "gate") {
    // component-base の featuregate（例: unrecognized feature gate: Foo。v1.11 以前の apiserver の util/feature では
    // unrecognized key: Foo）。
    return new RegExp(
      `(unrecognized (?:feature gate|key): |cannot set feature gate |invalid value of )${name}${nameEnd}`,
    ).test(text);
  }
  const forms = [
    // pflag（Kubernetes のコンポーネント）と、Go の flag（etcd）。
    `(unknown flag|flag provided but not defined|flag needs an argument): --?${name}${nameEnd}`,
    `invalid argument ".*" for .*--${name}${nameEnd}`,
    `invalid (boolean )?value ".*" for (flag )?-${name}${nameEnd}`,
  ];
  return forms.some((form) => new RegExp(form).test(text)) || refusedFields(text).some((f) => isField(option, f));
}

/** text に、option の名前か、受け取れなかった値として option と同じ値か、option の値のパスやアドレスがあるか。 */
function mentions(option: ChangedOption, text: string): boolean {
  const name = escapeRegExp(option.name);
  return option.kind === "gate"
    ? new RegExp(`(?<![\\w-])${name}${nameEnd}`).test(text)
    : new RegExp(`(?<![\\w-])--${name}${nameEnd}`).test(text) ||
        refusedFields(text).some(({ value }) => value === option.value) ||
        mentionsPlace(option.value, text);
}

/**
 * value がパスかアドレス（URL、ホスト:ポート）で、text にそのまま出てくるか。ファイルを開けないときなどのエラーは、起動オプションの
 * 名前を書かずに値だけを書く（例: --authorization-kubeconfig のファイルがないときの stat /no/such/kubeconfig: no such file or
 * directory）。true や 5 のような値は、関係のない行にも出てくるので探さない。
 */
function mentionsPlace(value: string, text: string): boolean {
  return /\w[/:]\w|^\/\w/.test(value) && new RegExp(`(?<![\\w./-])${escapeRegExp(value)}(?![\\w/-]|\\.\\w)`).test(text);
}

/** 設定の検証で受け取れなかった項目。 */
interface RefusedField {
  path: string;
  value: string;
}

/**
 * text にある、設定の検証のエラー（apimachinery の field.Error。例: KubeProxyConfiguration.Mode.ProxyMode: Invalid value:
 * "nftables": must be ...）の、項目と値。
 */
function refusedFields(text: string): RefusedField[] {
  return [...text.matchAll(/([\w.[\]-]+): (?:Invalid|Unsupported) value: (?:"([^"]*)"|([^\s:,\]]+))/g)].map(
    ([, path = "", quoted, bare = ""]) => ({ path, value: quoted ?? bare }),
  );
}

/** 項目の名前（パスの最後）が option の名前と、記号と大文字小文字を除いて同じで（ProxyMode と proxy-mode）、値も同じか。 */
function isField(option: ChangedOption, { path, value }: RefusedField): boolean {
  return value === option.value && plain(path.slice(path.lastIndexOf(".") + 1)) === plain(option.name);
}

function plain(name: string): string {
  return name.replace(/[^A-Za-z0-9]/g, "").toLowerCase();
}
