import { Anchor, Text } from "@mantine/core";
import { Link } from "react-router";
import { sortedStops } from "../breakpoint/breakpoints";
import { useBreakpoints } from "../breakpoint/useBreakpoints";
import { traceListUrl } from "./traceList";

/**
 * 記録の途中にブレークポイントで止まっているコンポーネントがあれば、記録を続けていることと、続きを実行する方法を出す。
 * 止まっていなければ何も出さない。止まっているあいだは、時間がたっても記録が終わらない（docs/decisions/0038-recording-while-paused.md）
 * ので、止めたまま忘れないようにする。linkToStop なら、記録を終えるボタンの場所も出す（ボタンが近くにないとき）。
 */
export function PausedRecordingNote({ linkToStop = false }: { linkToStop?: boolean }) {
  const { stops } = useBreakpoints();
  const components = sortedStops(stops).map((s) => s.component);
  if (components.length === 0) {
    return null;
  }
  return (
    <Text size="sm" role="status" aria-label="止まっているあいだの記録">
      {components.join("、")}{" "}
      がブレークポイントで止まっているので、記録を続けています。止まっているあいだは、時間がたっても自動では終わりません。続きは
      <Anchor component={Link} to="/breakpoints" target="_blank" inherit>
        ブレークポイントのページ（新しいタブ）
      </Anchor>
      で実行できます。
      {linkToStop ? (
        <>
          記録は
          <Anchor component={Link} to={traceListUrl()} inherit>
            トレースの一覧
          </Anchor>
          の「記録を終える」で終えられます。
        </>
      ) : null}
    </Text>
  );
}
