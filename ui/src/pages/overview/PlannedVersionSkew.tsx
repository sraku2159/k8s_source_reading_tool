import { useDebouncedValue } from "@mantine/hooks";
import { useMemo } from "react";
import { writtenPins, type ComponentPins } from "./componentPins";
import { startRequest } from "./kubernetesVersion";
import { useVersionSkew, type StartPlan } from "./useVersionSkew";
import { VersionSkewAlert } from "./VersionSkewAlert";

/** 書いている途中のバージョンでは調べず、入力が止まってから調べるための時間（ミリ秒）。 */
export const typingDelayMs = 300;

/**
 * 入力したバージョンで起動したときの組み合わせが、公式の範囲に入るかの知らせ。version は全体、pins はコンポーネントごとの
 * バージョン。コンポーネントごとの指定がなければ、すべて同じバージョンなので調べない。
 */
export function PlannedVersionSkew({ version, pins }: { version: string; pins: ComponentPins }) {
  const written = writtenPins(pins);
  // 指定を文字列にして、中身が変わったときだけ調べ直す。
  const [settled] = useDebouncedValue(JSON.stringify(startRequest({ version, pins: written })), typingDelayMs);
  return Object.keys(written).length === 0 ? null : <PlanSkew plan={settled} />;
}

function PlanSkew({ plan }: { plan: string }) {
  const parsed = useMemo(() => JSON.parse(plan) as StartPlan, [plan]);
  return <VersionSkewAlert skew={useVersionSkew(parsed)} />;
}
