import { create } from "@bufbuild/protobuf";
import type { Step } from "../../gen/trace/v1/trace_pb";
import { GoalStepRangeSchema, type GoalStepRange, type Trace } from "../../gen/ui/v1/ui_pb";
import { recordedNumber } from "../trace/stepNumber";
import { unrelatedIds } from "../trace/traceView";

/** サブゴールが持つ、トレースのステップの範囲（docs/decisions/0023-goal-driven-reading.md の 1）を作り、読む関数。 */

/** 範囲のうち、どのステップが入るかを決める項目。 */
export type RangeSteps = Pick<GoalStepRange, "from" | "to" | "stepIds">;

/**
 * トレースのいまの並びで from から to まで（両端を含む）の範囲を作る。並べ方があとで変わっても入る処理が変わらないように、
 * あいだのステップもすべて持たせる。
 */
export function makeStepRange(trace: Trace, from: string, to: string): GoalStepRange {
  const position = (id: string) => trace.steps.findIndex((s) => s.id === id);
  const stepIds = trace.steps.slice(position(from), position(to) + 1).map((s) => s.id);
  return create(GoalStepRangeSchema, { trace: trace.id, from, to, stepIds });
}

/**
 * 範囲に入るステップを、トレースの並びで返す。stepIds のない範囲（stepIds を足す前に保存したもの）は、両端のどちらかが
 * トレースになければ空にし、あれば、保存したときの並びで読む（savedWithoutSteps）。
 */
export function stepsInRange(trace: Trace, range: RangeSteps): Step[] {
  if (range.stepIds.length === 0) {
    return savedWithoutSteps(trace, range);
  }
  const ids = new Set(range.stepIds);
  return trace.steps.filter((s) => ids.has(s.id));
}

/**
 * stepIds のない範囲のステップ。並べ直す前（#1006 の前）に保存した範囲は、記録に届いた順（ID の番号の順）で from から to
 * まで。番号が to より後ろの from は、届いた順の範囲ではありえないので、並べ直したあとに保存したものとみて、いまの並びで
 * 読む。番号のない ID のトレースも、いまの並びで読む。
 */
function savedWithoutSteps(trace: Trace, { from, to }: RangeSteps): Step[] {
  const start = trace.steps.findIndex((s) => s.id === from);
  const end = trace.steps.findIndex((s) => s.id === to);
  if (start < 0 || end < 0) {
    return [];
  }
  const first = recordedNumber(from);
  const last = recordedNumber(to);
  if (first === undefined || last === undefined || first > last) {
    return trace.steps.slice(Math.min(start, end), Math.max(start, end) + 1);
  }
  return trace.steps.filter((s) => {
    const n = recordedNumber(s.id);
    return n !== undefined && n >= first && n <= last;
  });
}

/**
 * 範囲を読み始めるステップの ID。トレースの並びで最初の、送信したデータに関係するステップ。関係するステップがなければ、
 * 範囲の from。
 */
export function firstStepOf(trace: Trace, range: RangeSteps): string {
  const unrelated = unrelatedIds(trace);
  return stepsInRange(trace, range).find((s) => !unrelated.has(s.id))?.id ?? range.from;
}
