import { Alert, Code, Radio, Stack, Text } from "@mantine/core";
import type { ComponentPreview, RestoreProblem } from "../../gen/ui/v1/ui_pb";
import { changedOptions } from "./changedOptions";
import { lostSettings } from "./notRestored";

/**
 * 変えてある起動オプションと feature gate を、起動でも使うか、デフォルトに戻すかの選択（#994）。コンポーネントごとに選ぶ。値が起動する
 * バージョンに合うかは起動するまで分からないので、知らせずに外すことはせず、合わないときに何が起きるかを書く。reset は、
 * デフォルトに戻すことを選んだコンポーネントの名前。notRestored は、このツールを起動し直したあとに読み戻せなかったもの。変えていた値が
 * 分からないコンポーネントは、変えたものがないとは書かず、分からないことと、起動するとデフォルトの値になることを書く。
 */
export function ChangedSettings({
  components,
  notRestored,
  reset,
  onChange,
}: {
  components: readonly ComponentPreview[];
  notRestored: readonly RestoreProblem[];
  reset: readonly string[];
  onChange: (reset: string[]) => void;
}) {
  const changed = components
    .map((c) => ({ name: c.component, options: changedOptions(c.settings) }))
    .filter((c) => c.options.length > 0);
  const lost = lostSettings(notRestored);
  const unknown = lost ? (
    <Alert color="warning" title="変えていた起動オプションが分かりません">
      {lost.names.length > 0 ? `${lost.names.join("、")} の` : ""}
      前の起動の内容を読み戻せなかったので、設定のページで変えていた起動オプションと feature gate
      があったかは分かりません。起動すると、デフォルトの値になります。変えた値を使うときは、起動したあとに、設定のページで変え直してください。
    </Alert>
  ) : null;
  if (changed.length === 0) {
    return unknown ?? <Text size="sm">変えた起動オプションはありません。</Text>;
  }
  return (
    <>
      {unknown}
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
