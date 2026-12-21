import { createContext, useContext, useEffect, useState, type ReactNode } from "react";

/**
 * 開いているページが、保存したゴールのどれのものか（docs/decisions/0023-goal-driven-reading.md の 1「ヘッダーの下の今の
 * ゴールの並びには、ゴールと今のサブゴールをいつも出す」）。読む画面なら、読んでいるトレースを結んだゴールと、読んで
 * いるステップの今のサブゴール。subgoal は今のサブゴールの文で、なければ undefined。
 */
export interface PageGoal {
  goalId: string;
  title: string;
  subgoal?: string;
}

type Setter = (goal: PageGoal | undefined) => void;

const ValueContext = createContext<PageGoal | undefined>(undefined);
const SetterContext = createContext<Setter | undefined>(undefined);

/** ページのゴールを置く範囲。Layout が置き、ゴールの並び（GoalBar）が読む。 */
export function PageGoalProvider({ children }: { children: ReactNode }) {
  const [goal, setGoal] = useState<PageGoal>();
  return (
    <SetterContext value={setGoal}>
      <ValueContext value={goal}>{children}</ValueContext>
    </SetterContext>
  );
}

/** 今のページのゴール。どのページも渡していなければ undefined。 */
export function usePageGoalValue(): PageGoal | undefined {
  return useContext(ValueContext);
}

/**
 * 今のページのゴールを、ゴールの並びに渡す。ページを離れるか undefined を渡すと消す。範囲の外（部品だけのテストなど）では
 * 何もしない。
 */
export function usePageGoal(goal: PageGoal | undefined): void {
  const set = useContext(SetterContext);
  const { goalId = "", title = "", subgoal } = goal ?? {};
  useEffect(() => {
    if (!set || goalId === "") {
      return;
    }
    set({ goalId, title, subgoal });
    return () => set(undefined);
  }, [set, goalId, title, subgoal]);
}
