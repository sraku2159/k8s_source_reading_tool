import { Alert, Button, Group, Stack, Text } from "@mantine/core";
import { kubernetesSource } from "./kubernetesVersion";
import { describeReleaseList, releaseProblems, releasesOf } from "./releases";
import type { Releases } from "./useReleases";

/**
 * 最新の正式リリースと、選ぶ一覧をいつ確かめたか、確かめ直すボタン（docs/decisions/0039-release-list-and-default.md）。version は
 * 全体のバージョンの入力、onChoose は、最新のバージョンを入力に入れるとき。
 */
export function ReleaseNotice({
  releases: { list: response, failure, checking, check },
  version,
  disabled,
  onChoose,
}: {
  releases: Releases;
  version: string;
  disabled: boolean;
  onChoose: (version: string) => void;
}) {
  const sources = response?.sources ?? [];
  const list = releasesOf(sources, kubernetesSource);
  const latest = list?.releases[0]?.tag;
  const problems =
    failure === undefined
      ? releaseProblems(sources)
      : [
          {
            text: response
              ? "一覧を読み直せませんでした。前に読んだ一覧を出しています。"
              : "一覧を読めませんでした。バージョンを書けば、起動を試せます。",
            reason: failure,
          },
        ];
  const checkHours = Number(response?.checkInterval?.seconds ?? 0n) / 3600;
  return (
    <Stack component="section" aria-label="正式リリース" gap="xs">
      <Group gap="xs">
        {latest ? <Text size="sm">最新の正式リリースは {latest} です。</Text> : null}
        {latest && version.trim() !== latest ? (
          <Button variant="default" size="xs" disabled={disabled} onClick={() => onChoose(latest)}>
            {latest} を入力する
          </Button>
        ) : null}
        <Button variant="default" size="xs" loading={checking} onClick={check}>
          GitHub に確かめ直す
        </Button>
      </Group>
      {response ? (
        <Text size="sm" c="dimmed" maw={640}>
          {describeReleaseList(list, checkHours)}
        </Text>
      ) : null}
      {response === undefined && checking ? (
        <Text size="sm" c="dimmed">
          正式リリースの一覧を GitHub に確かめています。待たずに、バージョンを書いて起動できます。
        </Text>
      ) : null}
      {problems.length > 0 ? (
        <Alert color="neutral" title="正式リリースを確かめられませんでした">
          {problems.map(({ text, reason }) => (
            <Text key={text} size="sm">
              {text}理由: {reason}
            </Text>
          ))}
          <Text size="sm">
            取り込んだことのあるリリースのタグとコミットは、GitHub につながらなくても起動に使えます。
          </Text>
        </Alert>
      ) : null}
    </Stack>
  );
}
