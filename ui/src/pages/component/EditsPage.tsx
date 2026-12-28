import { Code, ConnectError } from "@connectrpc/connect";
import { Button, Group, Stack, Text, Title } from "@mantine/core";
import { useCallback, useState } from "react";
import { useParams } from "react-router";
import { useApi } from "../../api/ApiProvider";
import { readNotice } from "../../api/failure";
import { type Loadable, useReloadable } from "../../api/loadable";
import { useStepsEnded } from "../../cluster/useStepsEnded";
import type { SourceEdit, Unreadable } from "../../gen/ui/v1/ui_pb";
import { EmptyState } from "../../ui/EmptyState";
import { groupVersions, type VersionGroups } from "./editVersions";
import { Loading } from "../../ui/Loading";
import { VersionCard, VersionTraces } from "./VersionCard";
import { FailureAlert } from "../../ui/FailureAlert";
import { UnreadableNotice } from "../../ui/UnreadableNotice";

const listFailure = (err: unknown) => readNotice("バージョンの一覧", err);

/** 読めたバージョンと、読めないバージョンとトレース。 */
interface EditsList {
  groups: VersionGroups;
  unreadable: Unreadable[];
}

/** バージョンの一覧を読んだ結果。まだビルドしていないコンポーネントは list を持たない。 */
type EditsState = Loadable<{ list?: EditsList }>;

/**
 * component のバージョン（ListSourceEdits）とトレースの一覧（ListTraces）を読み、バージョンをトレースのあるなしで分ける。
 * 起動の手順が終わるたびと、イベントが欠けたときに読み直す（ビルドし直すとバージョンが増え、記録を終えるとトレースが増えるため）。
 */
function useEditVersions(component: string): EditsState {
  const { sourceEdits, traces } = useApi();
  const fetch = useCallback(
    async (signal: AbortSignal) => {
      const [edits, list] = await Promise.all([
        sourceEdits.listSourceEdits({ component }, { signal }).catch((err: unknown) => {
          if (ConnectError.from(err).code === Code.NotFound) {
            return undefined;
          }
          throw err;
        }),
        traces.listTraces({}, { signal }),
      ]);
      if (!edits) {
        return {};
      }
      const groups = groupVersions(component, edits.edits, list.traces);
      return { list: { groups, unreadable: [...edits.unreadable, ...list.unreadable] } };
    },
    [sourceEdits, traces, component],
  );
  const { value, reload } = useReloadable(fetch, listFailure);
  useStepsEnded(reload);
  return value;
}

/**
 * コンポーネントの書き換えのバージョンの一覧（docs/decisions/0029-source-edit-versions.md の案3）。トレースを取ったバージョンを上に
 * 新しい順に出し、そのバージョンで取ったトレースへのリンクを添える。トレースを取っていないバージョンは、件数を出してまとめて閉じておく。
 */
export function EditsPage() {
  const { component = "" } = useParams();
  const loaded = useEditVersions(component);
  switch (loaded.state) {
    case "loading":
      return <Loading>バージョンの一覧を取得中</Loading>;
    case "failed":
      return <FailureAlert failure={loaded.failure} />;
    case "loaded":
      return loaded.list ? (
        <EditsView {...loaded.list} />
      ) : (
        <EmptyState kind="reason">
          まだビルドしていないので、バージョンはありません。クラスタを起動すると表示されます。
        </EmptyState>
      );
  }
}

function EditsView({ groups, unreadable }: EditsList) {
  const total = groups.traced.length + groups.untraced.length;
  // 読めないトレースをどのバージョンで取ったかは分からないので、「取っていない」とは言い切らない。
  const uncertain = unreadable.some((u) => u.kind === "trace");
  return (
    <Stack component="section" aria-label="書き換えのバージョン" gap="sm">
      <Title order={2} size="h3">
        書き換えのバージョン
      </Title>
      <Text size="sm" c="dimmed">
        読む画面でソースを書き換えて「バージョンを残してビルドし直す」を押すと、バージョンが1つ増えます。トレースを取ったバージョンを上に新しい順に並べ、そのバージョンで取ったトレースを添えます。
      </Text>
      <UnreadableNotice items={unreadable} />
      {total === 0 ? (
        unreadable.some((u) => u.kind === "edit") ? null : (
          <EmptyState>まだバージョンはありません。</EmptyState>
        )
      ) : (
        <>
          <TracedVersions versions={groups.traced} uncertain={uncertain} />
          <UntracedVersions edits={groups.untraced} uncertain={uncertain} />
        </>
      )}
    </Stack>
  );
}

function TracedVersions({ versions, uncertain }: { versions: VersionGroups["traced"]; uncertain: boolean }) {
  return (
    <Stack component="section" aria-label="トレースを取ったバージョン" gap="xs">
      <Title order={3} size="h4">
        トレースを取ったバージョン（{versions.length} 件）
      </Title>
      {versions.length === 0 ? (
        <EmptyState>
          {uncertain
            ? "読めたトレースの中に、書き換えのバージョンで取ったものはありません。読めないトレースをどのバージョンで取ったかは分かりません。"
            : "トレースを取ったバージョンはまだありません。バージョンを残してビルドし直したあとにデータを送ると、ここに出ます。"}
        </EmptyState>
      ) : (
        versions.map((v) => (
          <VersionCard key={v.edit.id} edit={v.edit}>
            <VersionTraces traces={v.traces} />
          </VersionCard>
        ))
      )}
    </Stack>
  );
}

/**
 * トレースを取っていないバージョンのまとまり。件数を見出しに出し、開くボタンで中を出す。uncertain は、読めないトレースがあり、
 * 取っていないとは言い切れないこと。
 */
function UntracedVersions({ edits, uncertain }: { edits: readonly SourceEdit[]; uncertain: boolean }) {
  const [opened, setOpened] = useState(false);
  if (edits.length === 0) {
    return null;
  }
  return (
    <Stack component="section" aria-label="トレースを取っていないバージョン" gap="xs">
      <Group gap="sm">
        <Title order={3} size="h4">
          トレースを取っていないバージョン（{edits.length} 件）
        </Title>
        <Button size="compact-sm" variant="default" aria-expanded={opened} onClick={() => setOpened((o) => !o)}>
          {opened ? "閉じる" : "開いて見る"}
        </Button>
      </Group>
      <Text size="sm" c="dimmed">
        {uncertain
          ? "取ったトレースが見つからないバージョンです。まだデータを送っていないバージョンと、古いトレースを消したバージョンのほかに、読めないトレースを取ったバージョンも入っていることがあります。"
          : "取ったトレースが残っていないバージョンです。まだデータを送っていないバージョンと、古いトレースを消したバージョンが入ります。"}
      </Text>
      {opened ? (
        <Stack gap="xs">
          {edits.map((e) => (
            <VersionCard key={e.id} edit={e} />
          ))}
        </Stack>
      ) : null}
    </Stack>
  );
}
