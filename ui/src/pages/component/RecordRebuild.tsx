import { Checkbox } from "@mantine/core";
import type { RecordChoice } from "./useRebuild";

/** ビルドし直したコンポーネントの起動を、最初から記録するかを選ぶ入力。何を記録し、いつ終わり、どこで読めるかを添える。 */
export function RecordRebuild({ choice, disabled }: { choice: RecordChoice; disabled: boolean }) {
  return (
    <Checkbox
      label="起動を最初から記録する"
      description="ビルドし直したコンポーネントのプロセスを最初の命令の前で待たせ、観測を付けてから動かします。設定値の間違いなどですぐ終わっても、終わるまでに呼んだ関数を読めます。記録するのはこのコンポーネントだけです。起動が終わるか失敗すると記録も終わり、「トレース」の一覧に入ります。"
      checked={choice.record}
      disabled={disabled}
      onChange={(e) => choice.setRecord(e.currentTarget.checked)}
      maw={640}
    />
  );
}
