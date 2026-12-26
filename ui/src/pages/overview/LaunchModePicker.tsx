import { Radio, Stack } from "@mantine/core";
import type { ComponentPins } from "./componentPins";
import { canChooseLaunch, findLaunchChoice, launchChoice, launchChoices, type LaunchChoice } from "./launchMode";

/**
 * 合わせて起動するか、そのまま起動するかの選択（docs/decisions/0036-dynamic-capabilities.md の「ストリーム」）。すべて同じ
 * バージョンのときは選べないが、隠さずに、選べない理由と、どちらになるかを出す。pins は入力したコンポーネントごとの
 * バージョン、chosen は選んだもの（まだ選んでいなければ undefined）。
 */
export function LaunchModePicker({
  pins,
  chosen,
  disabled,
  onChange,
}: {
  pins: ComponentPins;
  chosen: LaunchChoice | undefined;
  disabled: boolean;
  onChange: (choice: LaunchChoice) => void;
}) {
  const selectable = canChooseLaunch(pins);
  return (
    <Radio.Group
      label="起動オプションの渡し方"
      description={
        selectable
          ? "あとで1つだけビルドし直すときも、同じ渡し方になります。"
          : "すべて同じバージョンで起動するときは、いつも「合わせて起動」になります。「コンポーネントごとに変える」でバージョンを書くと選べます。"
      }
      name="launch-mode"
      value={launchChoice(pins, chosen)}
      onChange={(value) => {
        const choice = findLaunchChoice(value);
        if (choice) {
          onChange(choice.value);
        }
      }}
      maw={640}
    >
      <Stack gap="xs" mt="xs">
        {launchChoices.map((c) => (
          <Radio
            key={c.value}
            value={c.value}
            label={c.label}
            description={c.note}
            disabled={disabled || !selectable}
          />
        ))}
      </Stack>
    </Radio.Group>
  );
}
