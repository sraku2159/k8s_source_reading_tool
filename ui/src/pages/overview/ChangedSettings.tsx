import { Code, Radio, Stack, Text } from "@mantine/core";
import type { ComponentPreview } from "../../gen/ui/v1/ui_pb";
import { changedOptions } from "./changedOptions";

/**
 * 変えてある起動オプションと feature gate を、起動でも使うか、デフォルトに戻すかの選択（#994）。コンポーネントごとに選ぶ。値が起動する
 * バージョンに合うかは起動するまで分からないので、知らせずに外すことはせず、合わないときに何が起きるかを書く。reset は、
 * デフォルトに戻すことを選んだコンポーネントの名前。
 */
export function ChangedSettings({
  components,
  reset,
  onChange,
}: {
  components: readonly ComponentPreview[];
  reset: readonly string[];
  onChange: (reset: string[]) => void;
}) {
  const changed = components
    .map((c) => ({ name: c.component, options: changedOptions(c.settings) }))
    .filter((c) => c.options.length > 0);
  if (changed.length === 0) {
    return <Text size="sm">変えた起動オプションはありません。</Text>;
  }
  return (
    <>
      <Text size="sm">
        設定のページで変えた起動オプションと feature gate
        は、バージョンを変えても残ります。起動するバージョンが値を受け取るかは、起動するまで分かりません。受け取らなければ、そのコンポーネントは起動に失敗します。
      </Text>
      {changed.map(({ name, options }) => (
        <Radio.Group
          key={name}
          label={name}
          description={
            <Code component="span" style={{ overflowWrap: "anywhere" }}>
              {options.join(" ")}
            </Code>
          }
          name={`reset-settings-${name}`}
          value={reset.includes(name) ? "reset" : "keep"}
          onChange={(v) => onChange(v === "reset" ? [...reset, name] : reset.filter((r) => r !== name))}
        >
          <Stack gap="xs" mt="xs">
            <Radio value="keep" label="変えた値のまま起動" />
            <Radio value="reset" label="デフォルトに戻して起動" description="上の値を渡さずに起動します。" />
          </Stack>
        </Radio.Group>
      ))}
    </>
  );
}
