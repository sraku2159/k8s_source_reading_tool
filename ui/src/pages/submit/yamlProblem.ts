import type { ErrorCode } from "yaml";

/** YAML のエラーの種類（yaml の ErrorCode）ごとの、直す所の説明。画面では「3行目の近く: …。」のように続ける。 */
export const yamlProblems: Readonly<Record<ErrorCode, string>> = {
  ALIAS_PROPS: "別名（*名前）に、アンカーかタグが付いています",
  BAD_ALIAS: "別名（*名前）の書き方が正しくありません",
  BAD_DIRECTIVE: "% で始まる指示の書き方が正しくありません",
  BAD_DQ_ESCAPE: '" で囲んだ文字の中に、使えない \\ の書き方があります',
  BAD_INDENT: "字下げがそろっていません",
  BAD_PROP_ORDER: "アンカーかタグの位置が正しくありません",
  BAD_SCALAR_START: "値を始められない文字（@ か `）で始まっています。引用符で囲んでください",
  BLOCK_AS_IMPLICIT_KEY: "1行の中に「キー: 値」の組が入れ子になっています",
  BLOCK_IN_FLOW: "{} か [] の中に、字下げで書く形が入っています",
  DUPLICATE_KEY: "同じキーが2つあります",
  IMPOSSIBLE: "読み取れない書き方があります",
  KEY_OVER_1024_CHARS: "キーが長すぎます（1024 文字まで）",
  MISSING_CHAR: "必要な記号（引用符、かっこ、カンマ、コロン、空白など）が足りません",
  MULTILINE_IMPLICIT_KEY: "キーが2行以上にわたっているか、コロンが抜けています",
  MULTIPLE_ANCHORS: "1つの値にアンカー（&名前）が2つ以上付いています",
  MULTIPLE_DOCS: "文書が2つ以上あります（--- で区切られています）",
  MULTIPLE_TAGS: "1つの値にタグ（!名前）が2つ以上付いています",
  NON_STRING_KEY: "キーが文字ではありません",
  RESOURCE_EXHAUSTION: "入れ子が深すぎるか、大きすぎて読めません",
  TAB_AS_INDENT: "字下げにタブを使っています。空白にしてください",
  TAG_RESOLVE_FAILED: "タグ（!名前）を解釈できません",
  UNEXPECTED_TOKEN: "ここには書けない文字があります",
  BAD_COLLECTION_TYPE: "タグ（!名前）と、値の形（オブジェクトか配列か）が合っていません",
};

/** 文書としては読めたのに、値にできなかったときの説明（参照先のない別名など）。 */
export const unresolvedProblem = "別名（*名前）に対応するアンカーがないか、値にできない書き方があります";
