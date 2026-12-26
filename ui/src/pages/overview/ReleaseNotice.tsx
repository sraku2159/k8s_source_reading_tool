import { Alert, Button, Group, Loader, Stack, Text } from "@mantine/core";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { kubernetesSource } from "./kubernetesVersion";
import { describeReleaseList, releaseProblems, releasesOf } from "./releases";
import type { Releases } from "./useReleases";

/**
 * 最新の正式リリースと、選ぶ一覧をいつ確かめたか、確かめ直すボタン（docs/decisions/0039-release-list-and-default.md）。version は
 * Kubernetes のバージョンの入力、onChoose は、最新のバージョンを入力に入れるとき。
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
  const checkHours = Number(response?.checkInterval?.seconds ?? 0n) / 3600;
  const stale = failure !== undefined;
  const problems = stale
    ? [
        {
          text: response
            ? "一覧を読み直せませんでした。前に読んだ一覧を出しています。"
            : "一覧を読めませんでした。バージョンを書けば、起動を試せます。",
          detail: failure,
        },
      ]
    : releaseProblems(sources);
  const description = response ? describeReleaseList(list, checkHours, stale) : "";
  return (
    <Stack component="section" aria-label="正式リリース" gap="xs">
      <Group gap="xs">
        {latest ? <Text size="sm">最新の正式リリースは {latest} です。</Text> : null}
        {latest && version.trim() !== latest ? (
          <Button variant="default" size="xs" disabled={disabled} onClick={() => onChoose(latest)}>
            {latest} を入力する
          </Button>
        ) : null}
        {/* loading を使うと、文字が消えて何をしているか分からないので、文字で出す。 */}
        <Button
          variant="default"
          size="xs"
          disabled={checking}
          aria-busy={checking}
          leftSection={checking ? <Loader size={14} /> : undefined}
          onClick={check}
        >
          {checking ? "GitHub に確かめています" : "GitHub に確かめ直す"}
        </Button>
      </Group>
      {description ? (
        <Text size="sm" c="dimmed" maw={640}>
          {description}
        </Text>
      ) : null}
      {response === undefined && checking ? (
        <Text size="sm" c="dimmed">
          正式リリースの一覧を GitHub に確かめています。待たずに、バージョンを書いて起動できます。
        </Text>
      ) : null}
      {problems.length > 0 ? (
        <Alert color="neutral" title="正式リリースを確かめられませんでした">
          <Text size="sm">
            {stale
              ? "このツールのバックエンドから読めませんでした。"
              : "リポジトリからタグの一覧を取れませんでした。ネットワークにつながっているかを確かめてください。"}
          </Text>
          {problems.map(({ text, detail }) => (
            <div key={text}>
              <Text size="sm">{text}</Text>
              <ErrorDetail text={detail} />
            </div>
          ))}
          <Text size="sm">
            取り込んだことのあるリリースのタグとコミットは、GitHub につながらなくても起動に使えます。
          </Text>
        </Alert>
      ) : null}
    </Stack>
  );
}
