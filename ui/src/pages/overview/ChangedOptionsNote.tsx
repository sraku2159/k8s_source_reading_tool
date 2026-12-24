import { Anchor, Code, Stack, Text } from "@mantine/core";
import { Link } from "react-router";
import type { Settings } from "../../gen/common/v1/common_pb";
import type { LogLine } from "../../gen/ui/v1/ui_pb";
import { componentPagePath } from "../component/componentPageLinks";
import { formatLogTime } from "../component/logLines";
import { changedOptions } from "./changedOptions";
import type { OptionError } from "./refusedOptions";

const wrap = { overflowWrap: "anywhere" } as const;

/** エラーの行を探すログを、読めているか。 */
export type LogReading = "loading" | "failed" | "read";

/** エラーの行が1つもないときの文。ログを読めていなければ、見つからなかったとは書かない。 */
const noErrorTexts: Record<LogReading, string> = {
  loading: "この起動オプションを挙げたエラーの行を、ログから探しています。",
  failed: "ログを読めないので、変えたことが原因かどうかは分かりません。",
  read: "この起動オプションを挙げたエラーの行は、ログに見つかっていません。変えたことが原因かどうかは分かりません。",
};

/**
 * 失敗したコンポーネント name に渡した、設定のページで変えた起動オプション settings と、ログのエラーの行との関係 errors。何も
 * 変えていなければ出さない。原因と言い切るのは、プロセスが自分で終わり（exited）、受け取れないと書いた行があるときだけにする。reading は、そのログを
 * 読めているか。
 */
export function ChangedOptionsNote({
  name,
  settings,
  errors,
  exited,
  reading,
}: {
  name: string;
  settings: Settings | undefined;
  errors: readonly OptionError<LogLine>[];
  exited: boolean;
  reading: LogReading;
}) {
  const options = changedOptions(settings);
  if (options.length === 0) {
    return null;
  }
  return (
    <Stack component="section" gap={4} aria-label="設定のページで変えた起動オプション">
      <Text size="sm" fw={600}>
        設定のページで変えた起動オプション
      </Text>
      <Code block style={{ whiteSpace: "pre-wrap", ...wrap }}>
        {options.join("\n")}
      </Code>
      {errors.map(({ option, relation, line }) => (
        <Stack key={option} gap={4} role="group" aria-label={`${option} とログの行`}>
          <Text size="sm">
            <Code style={wrap}>{option}</Code>
            {relation === "refused" && exited
              ? " を受け取れないというエラーを書いて、プロセスが終わりました。"
              : " と関係がありそうなエラーの行がありました。これが原因とは限りません。"}
          </Text>
          <Code block style={{ whiteSpace: "pre-wrap", ...wrap }}>
            {`${formatLogTime(line.time)} ${line.text}`}
          </Code>
        </Stack>
      ))}
      {errors.length === 0 ? <Text size="sm">{noErrorTexts[reading]}</Text> : null}
      <Text size="sm">
        値は
        <Anchor component={Link} to={componentPagePath(name, ".")} inherit>
          設定のページ
        </Anchor>
        で直せます。「クラスタを起動」を押したあとの確認で、デフォルトに戻して起動することもできます。
      </Text>
    </Stack>
  );
}
