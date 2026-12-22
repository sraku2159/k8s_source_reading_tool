import { Code, List, Stack, Text } from "@mantine/core";
import type { ArgAdjustment, LaunchArgs } from "../../gen/ui/v1/ui_pb";
import { envSetAction, findLaunchChoice } from "./launchMode";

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
      {undecided.map(({ action, args: unchanged, reason }) => (
        <Text key={`${action} ${reason}`} size="sm" aria-label="調べられなかったもの">
          {undecidedTexts[action] ?? action}: <Code style={{ overflowWrap: "anywhere" }}>{unchanged.join(" ")}</Code>
          （理由: {reason}）
        </Text>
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

/** 調べられなかったときに、実際にしたこと（UndecidedArgs.action の値ごと）。 */
const undecidedTexts: Record<string, string> = {
  kept: "バイナリが受け取るかを調べられなかったので、外さずに渡しました",
  "not-added": "足す必要があるかを調べられなかったので、足しませんでした",
  "env-not-set": "この環境変数が要るかを調べられなかったので、渡しませんでした",
};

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
