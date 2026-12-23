import { Code, List, Stack, Text } from "@mantine/core";
import type { ArgAdjustment, LaunchArgs } from "../../gen/ui/v1/ui_pb";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { envSetAction, findLaunchChoice } from "./launchMode";
import { undecidedGroups, type UndecidedGroup } from "./undecidedArgs";

/**
 * 最後の起動での起動オプションの渡し方と、このツールが変えたものと渡した環境変数、調べられずに変えなかったもの。args は、まだ
 * 起動していなければ undefined。
 */
export function LaunchArgsDetail({ args }: { args: LaunchArgs | undefined }) {
  if (args === undefined) {
    return (
      <Text size="sm" c="dimmed">
        まだ起動していません。
      </Text>
    );
  }
  const { mode, adjustments, undecided } = args;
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
      {undecidedGroups(undecided).map((g) => (
        <Undecided key={`${g.action} ${g.reason}`} group={g} />
      ))}
    </Stack>
  );
}

/** 変えた起動オプションと、渡した環境変数の数。 */
function summarize(adjustments: readonly ArgAdjustment[]): string {
  const env = adjustments.filter((a) => a.action === envSetAction).length;
  const options = adjustments.length - env;
  const changed =
    options > 0
      ? `このツールが、定義の起動オプションを ${options} 個変えました。`
      : "定義の起動オプションから変えたものはありません。";
  return env > 0 ? `${changed}環境変数を ${env} 個渡しました。` : changed;
}

/** 調べられずに変えなかったものと、したこと、原因、開くと見られる元の誤り。 */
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
