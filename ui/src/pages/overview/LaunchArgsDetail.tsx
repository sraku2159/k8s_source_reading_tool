import { Code, List, Stack, Text } from "@mantine/core";
import type { ArgAdjustment, LaunchArgs } from "../../gen/ui/v1/ui_pb";
import { findLaunchChoice } from "./launchMode";

/**
 * 最後の起動での起動オプションの渡し方と、このツールが変えたもの、合わせられずに定義のまま渡したもの。args は、まだ起動して
 * いなければ undefined。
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
        「{findLaunchChoice(mode)?.label ?? mode}」で起動しました。
        {adjustments.length > 0
          ? `このツールが、定義の起動オプションを ${adjustments.length} 個変えました。`
          : "定義の起動オプションから変えたものはありません。"}
      </Text>
      {adjustments.length > 0 ? (
        <List size="sm" spacing={4} aria-label="このツールが変えた起動オプション">
          {adjustments.map((a) => (
            <List.Item key={`${a.action} ${a.arg}`}>
              <Adjustment adjustment={a} />
            </List.Item>
          ))}
        </List>
      ) : null}
      {undecided.map(({ args: kept, reason }) => (
        <Text key={reason} size="sm" aria-label="調べられなかった起動オプション">
          バイナリが受け取るかを調べられなかったので、次の {kept.length} 個は定義のまま扱いました: {kept.join(" ")}
          （理由: {reason}）
        </Text>
      ))}
    </Stack>
  );
}

function Adjustment({ adjustment: { action, arg, reason } }: { adjustment: ArgAdjustment }) {
  const added = action === "added";
  return (
    <>
      {added ? "足した" : "外した"}: <Code style={{ overflowWrap: "anywhere" }}>{arg}</Code>{" "}
      {added ? reason : "ビルドしたバイナリに、この起動オプションがありません。"}
    </>
  );
}
