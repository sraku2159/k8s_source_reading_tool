import { NativeSelect } from "@mantine/core";
import { useState } from "react";
import { useComponentList } from "./useComponentList";
import type { FailureNotice } from "../../api/failure";
import { FailureAlert } from "../../ui/FailureAlert";

/** コンポーネントを選ぶ入力の状態。 */
export interface ComponentChoice {
  /** 選んでいるコンポーネント。選んでいなければ一覧の先頭、一覧が空なら空文字。 */
  selected: string;
  /** 選べるコンポーネント。 */
  options: readonly string[];
  choose: (component: string) => void;
  /** 一覧を読めなかったときの文。 */
  listError?: FailureNotice;
}

/**
 * コンポーネントの一覧を読み、その中から1つ選ぶ状態を持つ。initial は最初に選ぶもの。initial が一覧にまだないときも
 * 選んだままにする（一覧を読む前に開いたときなど）。
 */
export function useComponentChoice(initial = ""): ComponentChoice {
  const components = useComponentList();
  const [component, setComponent] = useState(initial);
  const names = components.state === "loaded" ? components.components.map((c) => c.name) : [];
  const options = component !== "" && !names.includes(component) ? [component, ...names] : names;
  return {
    selected: component || names[0] || "",
    options,
    choose: setComponent,
    listError: components.state === "failed" ? components.failure : undefined,
  };
}

/** コンポーネントを選ぶ入力。 */
export function ComponentSelect({ choice }: { choice: ComponentChoice }) {
  return (
    <NativeSelect
      label="コンポーネント"
      size="xs"
      value={choice.selected}
      onChange={(e) => choice.choose(e.currentTarget.value)}
      disabled={choice.options.length === 0}
      data={choice.options}
    />
  );
}

/** コンポーネントの一覧を読めなかったときの知らせ。読めていれば何も出さない。 */
export function ComponentListError({ choice }: { choice: ComponentChoice }) {
  return <FailureAlert failure={choice.listError} />;
}
