import { useState } from "react";
import { useComponentList } from "./useComponentList";

/** コンポーネントを選ぶ欄の状態。 */
export interface ComponentChoice {
  /** 選んでいるコンポーネント。選んでいなければ一覧の先頭、一覧が空なら空文字。 */
  selected: string;
  /** 選べるコンポーネント。 */
  options: readonly string[];
  choose: (component: string) => void;
  /** 一覧を読めなかったときの文。 */
  listError?: string;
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
    listError: components.state === "failed" ? components.message : undefined,
  };
}

/** コンポーネントを選ぶ欄。 */
export function ComponentSelect({ choice }: { choice: ComponentChoice }) {
  return (
    <label>
      コンポーネント{" "}
      <select
        value={choice.selected}
        onChange={(e) => choice.choose(e.target.value)}
        disabled={choice.options.length === 0}
      >
        {choice.options.map((n) => (
          <option key={n} value={n}>
            {n}
          </option>
        ))}
      </select>
    </label>
  );
}

/** コンポーネントの一覧を読めなかったときの知らせ。読めていれば何も出さない。 */
export function ComponentListError({ choice }: { choice: ComponentChoice }) {
  return choice.listError ? <p role="alert">コンポーネントの一覧を読めませんでした: {choice.listError}</p> : null;
}
