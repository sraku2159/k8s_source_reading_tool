import { SegmentedControl, useMantineColorScheme, type MantineColorScheme } from "@mantine/core";

/** 画面の色の選び方。auto は OS の設定に合わせる。 */
export const colorSchemeChoices: readonly { value: MantineColorScheme; label: string }[] = [
  { value: "auto", label: "OS に合わせる" },
  { value: "light", label: "明るい" },
  { value: "dark", label: "暗い" },
];

export const isColorScheme = (v: string): v is MantineColorScheme => colorSchemeChoices.some((c) => c.value === v);

/** 画面の色（明るい・暗い・OS に合わせる）を選ぶ。選んだものはブラウザに残り、次に開いたときも使う。 */
export function ColorSchemeControl() {
  const { colorScheme, setColorScheme } = useMantineColorScheme();
  return (
    <SegmentedControl
      size="xs"
      aria-label="画面の色"
      data={[...colorSchemeChoices]}
      value={colorScheme}
      onChange={(v) => {
        if (isColorScheme(v)) {
          setColorScheme(v);
        }
      }}
    />
  );
}
