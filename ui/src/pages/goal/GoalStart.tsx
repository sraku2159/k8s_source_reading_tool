import { Anchor, Button, Group, Paper, SimpleGrid, Stack, Text, TextInput, Title } from "@mantine/core";
import { useCallback, useState, type FormEvent, type ReactNode } from "react";
import { Link, useNavigate } from "react-router";
import { useApi } from "../../api/ApiProvider";
import type { FailureNotice } from "../../api/failure";
import { useFetched } from "../../api/loadable";
import { formatDateTime } from "../../api/timestamp";
import type { Goal } from "../../gen/ui/v1/ui_pb";
import { FailureAlert } from "../../ui/FailureAlert";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { operationLabel, traceLabel, traceListUrl, traceUrl } from "../trace/traceList";
import { describeGoalError, goalUrl, isValidTitle, tracesOutside } from "./goals";
import { StepGuide, type GuideStep } from "./StepGuide";

const fromQuestion: readonly GuideStep[] = [
  { title: "知りたいことを書いて、ゴールを立てる" },
  { title: "動かす YAML を送る", detail: "送ったあとの処理を記録し、トレースをゴールに入れます。" },
  { title: "トレースをサブゴールに分けて読む", detail: "トレースから、サブゴールの下書きを作れます。" },
  { title: "分かったことを結論に書いて、ゴールを閉じる" },
];

const fromTrace: readonly GuideStep[] = [
  { title: "処理を記録する", detail: "データを送るか、「記録を始める」を押してから kubectl で操作します。" },
  { title: "記録したトレースを読む" },
  {
    title: "知りたいことが決まったら、ゴールを立てる",
    detail: "ゴールのページの「このゴールのトレース」で、読んだトレースを入れます。",
  },
  { title: "サブゴールに分けて読み、分かったことを結論に書く" },
];

/** 出すトレースの数。残りはトレースの一覧で見る。 */
const shownTraces = 3;

/**
 * ゴールの始め方。知りたいことからゴールを立てる方法と、先に記録してからゴールを立てる方法の2つを、手順と、始めるための操作と
 * 一緒に出す。goals は、どのゴールにも入っていないトレースを選ぶのに使う（読めないゴールがあれば undefined で、トレースを出さない）。
 */
export function GoalStart({
  create,
  failure,
  goals,
}: {
  create: (title: string) => Promise<string | undefined>;
  failure: FailureNotice | undefined;
  goals: readonly Goal[] | undefined;
}) {
  return (
    <Stack component="section" aria-labelledby="goal-start-heading" gap="xs">
      <Title order={2} size="h4" id="goal-start-heading">
        ゴールの始め方
      </Title>
      <Text size="sm" c="dimmed">
        ゴールは、知りたいことと、それを調べたトレース、サブゴール、メモを1つにまとめたものです。始め方は2つあり、どちらも同じゴールのページになります。
      </Text>
      <SimpleGrid cols={{ base: 1, md: 2 }} spacing="md">
        <Way title="知りたいことから始める" steps={fromQuestion}>
          <NewGoal create={create} />
          <FailureAlert failure={failure} />
        </Way>
        <Way title="先に記録して、読みながら決める" steps={fromTrace}>
          {goals ? <UntiedTraces goals={goals} /> : null}
          <Group gap="sm">
            <Button
              component={Link}
              to="/submit"
              size="xs"
              variant="default"
              leftSection={<Glyph icon={actionIcons.send} size="small" />}
            >
              データを送る
            </Button>
            <Button
              component={Link}
              to={traceListUrl()}
              size="xs"
              variant="default"
              leftSection={<Glyph icon={actionIcons.startRecording} size="small" />}
            >
              トレースのページで記録を始める
            </Button>
          </Group>
        </Way>
      </SimpleGrid>
    </Stack>
  );
}

/** 始め方の1つ。手順の下に、始めるための操作を置く。 */
function Way({ title, steps, children }: { title: string; steps: readonly GuideStep[]; children: ReactNode }) {
  return (
    <Paper component="section" aria-label={title} withBorder p="md" radius="sm">
      <Stack gap="sm" h="100%">
        <Title order={3} size="h5">
          {title}
        </Title>
        <StepGuide label={`${title}ときの手順`} steps={steps} />
        <Stack gap="sm" mt="auto">
          {children}
        </Stack>
      </Stack>
    </Paper>
  );
}

/** ゴールを立てるフォーム。作れたら、そのゴールのページに移る。 */
function NewGoal({ create }: { create: (title: string) => Promise<string | undefined> }) {
  const [title, setTitle] = useState("");
  const [creating, setCreating] = useState(false);
  const navigate = useNavigate();
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setCreating(true);
    void create(title).then((id) => {
      setCreating(false);
      if (id) {
        void navigate(goalUrl(id), { viewTransition: true });
      }
    });
  };
  return (
    <form onSubmit={submit} aria-label="ゴールを立てる">
      <Group align="flex-end">
        <TextInput
          label="知りたいこと"
          placeholder="例: Deployment の replicas を変えると、だれが Pod を増やすか"
          value={title}
          onChange={(e) => setTitle(e.currentTarget.value)}
          style={{ flex: "1 1 18em" }}
        />
        <Button
          leftSection={<Glyph icon={actionIcons.newGoal} />}
          type="submit"
          disabled={!isValidTitle(title) || creating}
        >
          ゴールを立てる
        </Button>
      </Group>
    </form>
  );
}

const listFailure = (err: unknown) => describeGoalError("トレースの一覧の取得", err);

/** どのゴールにも入っていないトレースの、新しいもの。読めないときとないときは出さない（一覧はトレースのページで見られる）。 */
function UntiedTraces({ goals }: { goals: readonly Goal[] }) {
  const { traces } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) => traces.listTraces({}, { signal }).then((res) => ({ summaries: res.traces })),
    [traces],
  );
  const list = useFetched("all", fetch, listFailure);
  const untied =
    list.state === "loaded"
      ? tracesOutside(
          list.summaries,
          goals.flatMap((g) => g.traces),
        )
      : [];
  if (untied.length === 0) {
    return null;
  }
  return (
    <Stack gap={4}>
      <Text size="sm" fw={600} id="untied-traces">
        まだゴールに入っていないトレース
      </Text>
      <Stack component="ul" aria-labelledby="untied-traces" gap={4} m={0} p={0} style={{ listStyle: "none" }}>
        {untied.slice(0, shownTraces).map((t) => (
          <Group component="li" key={t.id} gap="sm">
            <Anchor component={Link} to={traceUrl(t.id)} size="sm" style={{ overflowWrap: "anywhere" }}>
              {traceLabel(t)}
            </Anchor>
            <Text size="sm" c="dimmed">
              {[operationLabel(t.object?.operation), formatDateTime(t.startedAt)].filter(Boolean).join("、")}
            </Text>
          </Group>
        ))}
      </Stack>
      {untied.length > shownTraces ? (
        <Text size="sm" c="dimmed">
          ほかに {untied.length - shownTraces} 件あります。
          <Anchor component={Link} to={traceListUrl()} inherit>
            トレースの一覧
          </Anchor>
          で見られます。
        </Text>
      ) : null}
    </Stack>
  );
}
