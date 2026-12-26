import { Code, List, Stack, Text } from "@mantine/core";
import type { ArgAdjustment, LaunchArgs } from "../../gen/ui/v1/ui_pb";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { changedOptions } from "./changedOptions";
import type { LaunchArgsStatus } from "./launchArgsStatus";
import { countChanges, envSetAction, findLaunchChoice } from "./launchMode";
import { undecidedGroups, type UndecidedGroup } from "./undecidedArgs";

/** 最後の起動での起動オプションの渡し方（status）。分からなければ、分からないことと理由を出す。 */
export function LaunchArgsDetail({ status }: { status: LaunchArgsStatus }) {
  return status.kind === "known" ? (
    <Known args={status.args} />
  ) : (
    <Text size="sm" c="dimmed">
      {missingTexts[status.kind]}
    </Text>
  );
}

/** 渡し方を出せないときの文。 */
const missingTexts: Record<Exclude<LaunchArgsStatus["kind"], "known">, string> = {
  unread: "状態をまだ読めていません。読めると、最後の起動での渡し方をここに出します。",
  "not-started": "まだ起動していません。",
  unknown:
    "最後の起動での渡し方は分かりません。渡し方はこのツールが動いているあいだだけ覚えているので、コンポーネントを起動したあとに、このツールを起動し直したと見られます。クラスタを起動し直すと、ここに出ます。",
};

/** 起動オプションの渡し方と、このツールが変えたものと渡した環境変数、設定のページで変えたもの、調べられずに変えなかったもの。 */
function Known({ args }: { args: LaunchArgs }) {
  const { mode, adjustments, undecided, settings } = args;
  const changed = changedOptions(settings);
  return (
    <Stack gap="xs">
      <Text size="sm">
        「{findLaunchChoice(mode)?.label ?? mode}」で起動しました。{summarize(adjustments)}
      </Text>
      {adjustments.length > 0 ? (
        <List size="sm" spacing={4} aria-label="このツールが変えたもの">
          {adjustments.map((a) => (
            <List.Item key={`${a.action} ${a.arg}`}>
              <Adjustment adjustment={a} />
            </List.Item>
          ))}
        </List>
      ) : null}
      {changed.length > 0 ? (
        <Text size="sm">
          設定のページで変えた起動オプションを渡しました:{" "}
          <Code style={{ overflowWrap: "anywhere" }}>{changed.join(" ")}</Code>
        </Text>
      ) : null}
      {undecidedGroups(undecided).map((g) => (
        <Undecided key={`${g.action} ${g.reason}`} group={g} />
      ))}
    </Stack>
  );
}

/** 変えた起動オプションと、渡した環境変数の数。 */
function summarize(adjustments: readonly ArgAdjustment[]): string {
  const { options, env } = countChanges(adjustments);
  const changed =
    options > 0
      ? `このツールが、定義の起動オプションを ${options} 個変えました。`
      : "このツールが、定義の起動オプションから変えたものはありません。";
  return env > 0 ? `${changed}環境変数を ${env} 個渡しました。` : changed;
}

/** 調べられずに変えなかったものと、したこと、原因、開くと見られる元のエラー。 */
function Undecided({ group: { action, args, reason, detail } }: { group: UndecidedGroup }) {
  return (
    <Stack gap={2} role="group" aria-label="調べられなかったもの">
      <Text size="sm">
        {action}: <Code style={{ overflowWrap: "anywhere" }}>{args.join(" ")}</Code>
      </Text>
      <Text size="sm">理由: {reason}</Text>
      <ErrorDetail text={detail} />
    </Stack>
  );
}

/** 変えたことの名前（ArgAdjustment.action の値ごと）。 */
const adjustmentNames: Record<string, string> = {
  removed: "外した",
  added: "足した",
  [envSetAction]: "渡した環境変数",
};

function Adjustment({ adjustment: { action, arg, reason } }: { adjustment: ArgAdjustment }) {
  return (
    <>
      {adjustmentNames[action] ?? action}: <Code style={{ overflowWrap: "anywhere" }}>{arg}</Code>{" "}
      {action === "removed" ? "ビルドしたバイナリに、この起動オプションがありません。" : reason}
    </>
  );
}
