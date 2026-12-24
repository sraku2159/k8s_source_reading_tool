/** ステップの取り出した値の1行。value が undefined なら、空の文字列か、記録したときに読めなかった値（記録の中では区別がない）。 */
export interface ExtractedRow {
  /** 観測する箇所の定義に書いた値の名前（例: attempts）。 */
  name: string;
  /** 何の値かの名前。知らない値では undefined。 */
  label?: string;
  value?: string;
  /** 値の読み方の説明。 */
  note?: string;
}

interface Meaning {
  label: string;
  /** 値ごとの説明。 */
  note?: (value: string) => string | undefined;
}

/** kube-apiserver が自分に要求するときのユーザー（Kubernetes の user.APIServerUser）。 */
const apiserverUser = "system:apiserver";

/**
 * 組み込みの観測する箇所が取り出す値の意味（internal/adapter/probecatalog/builtin の値の名前）。出す順に並べる。
 * 使う人が足した値など、ここにない値は、名前だけで出す。
 */
const meanings: ReadonlyMap<string, Meaning> = new Map<string, Meaning>([
  [
    "attempts",
    {
      label: "スケジューリングの試行回数",
      note: (v) => `この Pod のスケジューリングは ${v} 回目です。回数には、このステップの試行も入ります。`,
    },
  ],
  [
    "requester",
    {
      label: "要求したユーザー",
      note: (v) =>
        (v === apiserverUser ? "kube-apiserver が、別の要求の途中などで、自分に要求しました。" : "") +
        "この書き込みの前に、同じ goroutine が呼んだ admission.NewAttributesRecord の引数から読みました。",
    },
  ],
  ["node", { label: "割り当てる Node" }],
  ["code", { label: "スケジューリングの失敗の Status の Code" }],
  ["namespace", { label: "名前空間" }],
  ["name", { label: "名前" }],
  ["generateName", { label: "名前の先頭（metadata.generateName）" }],
  ["uid", { label: "UID" }],
  ["ownerUID", { label: "持ち主の UID" }],
  ["resource", { label: "リソース" }],
  ["resourceVersion", { label: "resourceVersion" }],
  ["key", { label: "キー（etcd か workqueue）" }],
  ["revision", { label: "etcd の revision" }],
  [
    "expectedRevision",
    {
      label: "書く前に比べた revision",
      note: (v) => (v === "0" ? "キーがまだないことを確かめてから書きます（作成）。" : undefined),
    },
  ],
  ["succeeded", { label: "etcd への書き込みが成功したか" }],
  ["watchID", { label: "watch の ID" }],
  ["index", { label: "watch の応答の中の位置（0 から）" }],
  ["podIP", { label: "Pod の IP" }],
  ["servicePort", { label: "Service のポート" }],
  ["clusterIP", { label: "ClusterIP" }],
  ["port", { label: "ポート番号" }],
  ["protocol", { label: "プロトコル" }],
  ["chain", { label: "ルールを書いた chain" }],
  ["parentGoroutine", { label: "この goroutine を作った goroutine" }],
]);

/**
 * kube-proxy の書き込みから1バイトずつ取り出した ClusterIP を、1つの IPv4 アドレスの値 clusterIP にまとめる。IPv4 として
 * 読めなければ（IPv6、読めなかったバイトがある）、そのまま返す。
 */
function joinClusterIP(extracted: Readonly<Record<string, string>>): Readonly<Record<string, string>> {
  const at = (i: number) => extracted[`clusterIP${i}`] ?? "";
  const length = extracted.clusterIPLen;
  // 16バイトの形は、IPv4-mapped IPv6 アドレス（::ffff:a.b.c.d）だけを IPv4 とみなす。
  const first = length === "4" ? 0 : length === "16" && at(10) === "255" && at(11) === "255" ? 12 : undefined;
  if (first === undefined) {
    return extracted;
  }
  const bytes = [0, 1, 2, 3].map((i) => at(first + i));
  if (bytes.includes("")) {
    return extracted;
  }
  const rest = Object.entries(extracted).filter(([name]) => !/^clusterIP(Len|\d+)$/.test(name));
  return { ...Object.fromEntries(rest), clusterIP: bytes.join(".") };
}

/** ステップの取り出した値を、意味の分かる値、知らない値（名前の順）の順の行にする。 */
export function extractedRows(extracted: Readonly<Record<string, string>>): ExtractedRow[] {
  const values = joinClusterIP(extracted);
  const known = [...meanings.keys()].filter((name) => name in values);
  const unknown = Object.keys(values)
    .filter((name) => !meanings.has(name))
    .toSorted();
  return [...known, ...unknown].map((name) => {
    const meaning = meanings.get(name);
    const value = values[name] || undefined;
    return { name, label: meaning?.label, value, note: value === undefined ? undefined : meaning?.note?.(value) };
  });
}
