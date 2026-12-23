import { Alert, Button, Collapse, Group, Stack, Text, TextInput } from "@mantine/core";
import { useId, useState } from "react";
import type { Component, ComponentSource } from "../../gen/ui/v1/ui_pb";
import { describePins, pinPlaceholder, type ComponentPins } from "./componentPins";

/**
 * コンポーネントごとのバージョンの入力（docs/decisions/0036-dynamic-capabilities.md の「画面の流れ」の1）。ふだんは閉じて
 * おき、別のバージョンにしたコンポーネントがあれば、閉じていてもどれかを書く。pins は入力の値、sources は最後の起動の
 * 参照先。unchecked は、コンポーネントの一覧を読めず、pins のコンポーネントが定義にあるかを確かめていないこと（このとき
 * 入力は出ないので、pins は最後の起動での指定のままか、空）。
 */
export function ComponentVersionInputs({
  components,
  sources,
  pins,
  unchecked,
  disabled,
  onChange,
}: {
  components: readonly Component[];
  sources: readonly ComponentSource[];
  pins: ComponentPins;
  unchecked: boolean;
  disabled: boolean;
  onChange: (pins: ComponentPins) => void;
}) {
  const [opened, setOpened] = useState(false);
  const region = useId();
  const mixed = describePins(pins);
  return (
    <Stack gap="xs" align="flex-start">
      <Group gap="xs">
        <Button
          variant="default"
          size="xs"
          aria-expanded={opened}
          aria-controls={region}
          onClick={() => setOpened((o) => !o)}
        >
          {opened ? "コンポーネントごとの入力を閉じる" : "コンポーネントごとに変える"}
        </Button>
        <Button variant="default" size="xs" disabled={disabled || mixed === undefined} onClick={() => onChange({})}>
          全部そろえる
        </Button>
        <Text size="sm" aria-label="別のバージョンにするコンポーネント">
          {describePlan(mixed, unchecked)}
        </Text>
      </Group>
      {unchecked && mixed !== undefined ? (
        <Alert color="neutral" aria-label="確かめていない指定">
          コンポーネントの一覧を読めなかったため、この指定のコンポーネントが、いまの定義にあるかを確かめていません。定義から外したものが入っていると、クラスタは起動しません。「全部そろえる」を押すと、この指定をすべて外せます。
        </Alert>
      ) : null}
      <Collapse id={region} expanded={opened} w="100%">
        <Stack gap="xs" maw={640}>
          <Text size="sm" c="dimmed">
            バージョンを書いたコンポーネントだけを、そのバージョンからビルドします。組み合わせによっては起動に失敗します。失敗の理由は、図のコンポーネントを押すと読めます。バージョンを増やすと、ビルドの時間とディスクの使用量も増えます。「全部そろえる」は、ここの入力をすべて空にします（押しただけでは起動しません）。
          </Text>
          {components.length === 0 ? (
            <Alert color="neutral">コンポーネントの一覧を読めるまで、入力は出ません。</Alert>
          ) : (
            components.map(({ name }) => (
              <TextInput
                key={name}
                label={`${name} のバージョン`}
                placeholder={pinPlaceholder(name, sources)}
                value={pins[name] ?? ""}
                disabled={disabled}
                onChange={(e) => onChange({ ...pins, [name]: e.currentTarget.value })}
              />
            ))
          )}
        </Stack>
      </Collapse>
    </Stack>
  );
}

/** 別のバージョンにするコンポーネントの説明。mixed は describePins の結果。確かめていない指定は、起動するとは書かない。 */
function describePlan(mixed: string | undefined, unchecked: boolean): string {
  if (mixed === undefined) {
    return "すべて全体のバージョンで起動します。";
  }
  return unchecked ? `${mixed} を指定しています（最後の起動と同じ）。` : `${mixed} で起動します。`;
}
