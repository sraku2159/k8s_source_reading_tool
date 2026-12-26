// クラスタのデータを消すときに、消えるものと残るものを書いた文。起動の前の確認の「消して起動」（StartConfirmModal）と、
// 「データを初期化」の確認（ResetDataConfirmModal）で同じ文を使う。消すのは、各コンポーネントのデータディレクトリだけ
// （internal/adapter/componentruntime/process の ResetData）。

/** 消えるもの。「〜を消し」「〜が消えます」のように、あとに助詞を続ける。 */
export const removedObjects = "作成した Deployment や Pod などのすべてのオブジェクト";

/** 残るもの。あとに助詞を続ける。 */
export const keptRecords = "ゴール、トレース、スナップショット";
