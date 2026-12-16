import { NativeSelect } from "@mantine/core";
import { useTone } from "./ToneContext";
import { toneIds, tones, type ToneId } from "./tones";

const data = tones.map((t) => ({ value: t.id, label: t.label }));

const isToneId = (v: string): v is ToneId => toneIds.some((id) => id === v);

/** 背景と線の灰色の色調を選ぶ。選んだものはブラウザに残り、次に開いたときも使う。 */
export function ToneControl() {
  const { tone, choose } = useTone();
  return (
    <NativeSelect
      size="xs"
      aria-label="色調"
      data={data}
      value={tone}
      onChange={(e) => {
        const v = e.currentTarget.value;
        if (isToneId(v)) {
          choose(v);
        }
      }}
    />
  );
}
