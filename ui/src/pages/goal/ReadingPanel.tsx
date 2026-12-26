import { Alert, Button, Group, List, Stack, Text } from "@mantine/core";
import { useCallback, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { useFetched } from "../../api/loadable";
import type { Goal } from "../../gen/ui/v1/ui_pb";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { ChangeNoteAlert } from "../probes/ChangeNoteAlert";
import { useCurrentGoal, type ReadResult } from "./CurrentGoal";
import { describeFailure, describeGoalError, describeUnsavedProbes, leaveEffect } from "./goals";
import { FailureAlert } from "../../ui/FailureAlert";

/**
 * ゴールのページで、このゴールを読んでいるか（ブレークポイントと観測する箇所がこのゴールのものか）と、読み始める操作、やめる操作
 * を出す。ページを開いただけでは替えないので、押すと何が替わるかをボタンの前に書く。
 */
export function ReadingPanel({ goal }: { goal: Goal }) {
  const { current, changes, busy, read, leave } = useCurrentGoal();
  // goal を読んだあとに、読んでいるゴールを替えたか。替えていれば、読んでいたあいだに保存したブレークポイントが goal に入っていない。
  const [opened] = useState(changes);
  const [result, setResult] = useState<ReadResult>();
  if (current.state === "loading") {
    return null;
  }
  if (current.state === "failed") {
    return <FailureAlert failure={current.failure} />;
  }
  const start = (discard: boolean) => void read(goal.id, discard).then(setResult);
  if (current.goal?.id === goal.id) {
    return (
      <Stack gap="xs">
        <Alert role="note" variant="light" title="このゴールを読んでいます">
          <Stack gap="xs">
            <Text size="sm">
              ブレークポイントと観測する箇所は、このゴールのものです。置く、足す、外すと、このゴールに保存します。
            </Text>
            <Group gap="sm">
              <Button
                variant="default"
                leftSection={<Glyph icon={actionIcons.detach} />}
                loading={busy}
                onClick={() => {
                  setResult(undefined);
                  void leave();
                }}
              >
                このゴールをやめる
              </Button>
              <Text size="sm" c="dimmed" style={{ flex: "1 1 16em" }}>
                {leaveEffect}
              </Text>
            </Group>
          </Stack>
        </Alert>
        {result?.state === "opened" ? <OpenedNotices result={result} /> : null}
      </Stack>
    );
  }
  return (
    <Stack gap="xs">
      <Alert role="note" variant="light" color="neutral" title="このゴールは表示しているだけです">
        <Stack gap="xs">
          <Text size="sm">
            {current.goal
              ? `ブレークポイントと観測する箇所は、いま読んでいるゴール「${current.goal.title}」のものです。`
              : "いま読んでいるゴールはありません。"}
            「このゴールで読む」を押すと、置いてあるブレークポイントを外して、このゴールに保存した
            {changes === opened ? savedCount(goal) : <SavedCountNow key={changes} id={goal.id} />}
            に替えます。観測する箇所も、このゴールのものに替えます。止まっているコンポーネントは、動き出すことがあります。
          </Text>
          <Group>
            <Button leftSection={<Glyph icon={actionIcons.read} />} loading={busy} onClick={() => start(false)}>
              このゴールで読む
            </Button>
          </Group>
        </Stack>
      </Alert>
      {result?.state === "unsaved" ? (
        <UnsavedProbesNotice
          lines={describeUnsavedProbes(result.probes)}
          busy={busy}
          onDiscardAndRead={() => start(true)}
        />
      ) : null}
      {result?.state === "unavailable" ? (
        <Alert color="warning" aria-label="このゴールで読めませんでした">
          この起動のしかたではブレークポイントを使えないので、替えていません。ゴールの中身は書き換えて保存できます。
        </Alert>
      ) : null}
      {result?.state === "failed" ? <FailureAlert failure={result.failure} /> : null}
    </Stack>
  );
}

const savedCountFailure = (err: unknown) => describeGoalError("ゴールの取得", err);
const savedCount = (goal: Goal) => ` ${goal.breakpoints.length} 件`;

/**
 * id のゴールに保存したブレークポイントの今の件数を、GetGoal で読んで出す。読めるまでと、読めなかったときは、件数を書かない。
 * ページのゴールごと読み直さないのは、書きかけの文を消さないため。
 */
function SavedCountNow({ id }: { id: string }) {
  const { goals } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) => goals.getGoal({ id }, { signal }).then((res) => ({ goal: res.goal })),
    [goals, id],
  );
  const now = useFetched(id, fetch, savedCountFailure);
  return now.state === "loaded" && now.goal ? savedCount(now.goal) : "もの";
}

/** 替えたときの、置けなかったブレークポイントと、記録の途中に反映できなかった観測する箇所の知らせ。 */
function OpenedNotices({ result }: { result: Extract<ReadResult, { state: "opened" }> }) {
  return (
    <>
      {result.failures.length > 0 ? (
        <Alert color="warning" aria-label="置けなかったブレークポイント">
          <Text size="sm">次のブレークポイントは今置けませんでした。場所はゴールに残しています。</Text>
          <List size="sm">
            {result.failures.map((f, i) => (
              <List.Item key={i}>
                {describeFailure(f)}
                <ErrorDetail text={f.message} />
              </List.Item>
            ))}
          </List>
        </Alert>
      ) : null}
      {result.probeNote ? (
        <ChangeNoteAlert
          note={result.probeNote}
          label="記録中のトレースに反映できなかった観測する箇所"
          lead="観測する箇所をこのゴールのものに替えましたが、記録の途中のトレースに反映できなかったものがあります。"
        />
      ) : null}
    </>
  );
}

/**
 * 読み始めると外れる観測する箇所の変更 lines と、外して読み始めるボタン（docs/decisions/0031-goal-store.md の「観測する箇所を
 * ゴールごとに持つ形」。本人の決め: 消える前に出す）。
 */
function UnsavedProbesNotice({
  lines,
  busy,
  onDiscardAndRead,
}: {
  lines: string[];
  busy: boolean;
  onDiscardAndRead: () => void;
}) {
  return (
    <Alert color="warning" aria-label="このゴールで読むと外れる観測する箇所">
      <Stack gap="xs">
        <Text size="sm">
          読んでいるゴールがないときの観測する箇所の変更は、どのゴールにも保存していません。このゴールで読むと、次の
          {lines.length}
          件の変更が外れます。
        </Text>
        <List size="sm">
          {lines.map((l) => (
            <List.Item key={l} style={{ overflowWrap: "anywhere" }}>
              {l}
            </List.Item>
          ))}
        </List>
        <Text size="sm">まだ替えていません。ブレークポイントと観測する箇所は前のままです。</Text>
        <Group>
          <Button
            variant="default"
            leftSection={<Glyph icon={actionIcons.detach} />}
            loading={busy}
            onClick={onDiscardAndRead}
          >
            変更を外してこのゴールで読む
          </Button>
        </Group>
      </Stack>
    </Alert>
  );
}
