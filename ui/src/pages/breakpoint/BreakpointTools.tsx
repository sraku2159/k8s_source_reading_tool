import { Alert, Anchor, Badge, Box, Button, Code, Group, Paper, Stack, Text, TextInput, Title } from "@mantine/core";
import { useDisclosure } from "@mantine/hooks";
import { useState } from "react";
import { Link } from "react-router";
import { findState } from "../../cluster/componentState";
import { useComponentStates } from "../../cluster/useComponentStates";
import type { Breakpoint, BreakpointStopped } from "../../gen/ui/v1/ui_pb";
import { ActionError } from "../../ui/ActionError";
import { AppModal } from "../../ui/AppModal";
import { closeWhenDone } from "../../ui/closeWhenDone";
import { EmptyState } from "../../ui/EmptyState";
import { Glyph } from "../../ui/Glyph";
import { actionIcons, breakpointStateIcon } from "../../ui/icons";
import {
  breakpointStateView,
  describeLocation,
  describeStopLocation,
  notRunningNotice,
  overlapNotice,
  parseLocation,
  sortedStops,
  stopKey,
} from "./breakpoints";
import { useBreakpointStack, useLoadBreakpointValue } from "./useBreakpointStack";
import { useBreakpoints } from "./useBreakpoints";
import { useParsedForm } from "./useParsedForm";
import { Loading } from "../component/Loading";
import { goalsUrl } from "../goal/goals";
import { ComponentListError, ComponentSelect, useComponentChoice } from "../overview/ComponentSelect";
import { formatClock } from "../trace/traceView";
import { StackFrames } from "../values/StackFrames";

/**
 * ブレークポイントを置いて使う部品。ブレークポイントのページと、読む画面とゴールのページの横のパネルの「ブレークポイント」タブで使う。
 * 「ブレークポイントを置く」を押すとモーダルが開き、コンポーネントを選んで関数か「ファイル:行」に置く。置けたらモーダルを
 * 閉じる。置くことは読む前の準備の補足的な操作で、入力が狭い横のパネルで折り返して止まったところを押し下げないよう、
 * モーダルにする（docs/decisions/0023-goal-driven-reading.md の 7）。止まったところのスタックと引数・ローカル変数、
 * 置いたものの一覧はパネルに出し、続きの実行と外すこともパネルでする。
 * 止まったことと動き出したことはイベントで届くので、ほかの画面で止まっても、開けばここに出る。
 */
export function BreakpointTools() {
  const { list, stops, actionError, set, clear, resume } = useBreakpoints();
  const [adding, { open, close }] = useDisclosure(false);
  const breakpoints = list.state === "loaded" ? list.breakpoints : [];
  return (
    <Stack gap="md">
      <Group>
        <Button leftSection={<Glyph icon={actionIcons.placeBreakpoint} />} aria-haspopup="dialog" onClick={open}>
          ブレークポイントを置く
        </Button>
      </Group>
      <AppModal opened={adding} title="ブレークポイントを置く" onClose={close}>
        <Text size="sm" c="dimmed">
          止めたいコンポーネントと位置を選んで置きます。処理がそこを通るとコンポーネントが止まり、スタックと変数を見られます。止まっているあいだ、そのコンポーネントは応答しません。
        </Text>
        <SetForm onSet={(component, location) => closeWhenDone(set(component, location), close)} />
        <ActionError message={actionError} />
      </AppModal>
      {/* モーダルを開いているあいだは、失敗をモーダルの中に出す。 */}
      {adding ? null : <ActionError message={actionError} />}
      <StopsSection stops={sortedStops(stops)} breakpoints={breakpoints} onResume={resume} />
      <Title order={2} size="h3">
        置いたブレークポイント
      </Title>
      <BreakpointListView list={list} onClear={clear} />
    </Stack>
  );
}

function SetForm({ onSet }: { onSet: ReturnType<typeof useBreakpoints>["set"] }) {
  const choice = useComponentChoice();
  const { selected } = choice;
  const { states } = useComponentStates();
  const notRunning = notRunningNotice(selected, findState(states, selected)?.process);
  const { text, setText, inputError, busy, submit } = useParsedForm(
    (t) => {
      const parsed = parseLocation(t);
      return parsed.ok ? { ok: true, value: parsed.location } : parsed;
    },
    (location) => onSet(selected, location),
  );

  return (
    <form aria-label="ブレークポイントを置く" onSubmit={submit}>
      <Stack gap="xs">
        <ComponentSelect choice={choice} />
        {notRunning ? (
          <Alert color="info" role="note" aria-label="動いていないコンポーネントの案内">
            {notRunning}{" "}
            <Anchor component={Link} to={goalsUrl()} viewTransition inherit>
              ゴールの一覧
            </Anchor>
          </Alert>
        ) : null}
        <TextInput
          label="位置"
          size="xs"
          data-autofocus
          value={text}
          placeholder="関数の名前か ファイル:行（例: pkg/controller/deployment/deployment_controller.go:590）"
          onChange={(e) => setText(e.currentTarget.value)}
          styles={{ input: { fontFamily: "var(--mantine-font-family-monospace)" } }}
          error={
            inputError ? (
              <span role="alert" aria-label="位置の指定の誤り">
                {inputError}
              </span>
            ) : undefined
          }
        />
        <Group justify="flex-end">
          <Button
            leftSection={<Glyph icon={actionIcons.placeBreakpoint} />}
            type="submit"
            disabled={busy || selected === ""}
          >
            置く
          </Button>
        </Group>
        <ComponentListError choice={choice} />
      </Stack>
    </form>
  );
}

function StopsSection({
  stops,
  breakpoints,
  onResume,
}: {
  stops: readonly BreakpointStopped[];
  breakpoints: readonly Breakpoint[];
  onResume: (component: string) => Promise<boolean>;
}) {
  if (stops.length === 0) {
    return (
      <Text size="sm" c="dimmed" aria-label="止まっているコンポーネント">
        止まっているコンポーネントはありません
      </Text>
    );
  }
  return (
    <Stack component="ol" aria-label="止まっているコンポーネント" gap="sm" m={0} p={0} style={{ listStyle: "none" }}>
      {stops.map((s) => (
        <StopItem key={stopKey(s)} stop={s} breakpoints={breakpoints} onResume={onResume} />
      ))}
    </Stack>
  );
}

function StopItem({
  stop,
  breakpoints,
  onResume,
}: {
  stop: BreakpointStopped;
  breakpoints: readonly Breakpoint[];
  onResume: (component: string) => Promise<boolean>;
}) {
  const [resuming, setResuming] = useState(false);
  const stack = useBreakpointStack(stop.component, stopKey(stop));
  const load = useLoadBreakpointValue(stop.component);
  return (
    <Paper
      component="li"
      aria-label={`止まっている ${stop.component}`}
      withBorder
      p="sm"
      radius="sm"
      style={{ borderLeft: "4px solid var(--mantine-color-flow-filled)" }}
    >
      <Stack gap="xs">
        <Group justify="space-between" align="flex-start" gap="xs">
          <Text size="sm" style={{ flex: "1 1 24em" }}>
            <Text span fw={600} inherit>
              {stop.component}
            </Text>{" "}
            が <Code style={{ overflowWrap: "anywhere" }}>{describeStopLocation(stop, breakpoints)}</Code>{" "}
            で止まっています（goroutine {stop.goroutine.toString()}、{formatClock(stop.time)}）
          </Text>
          <Button
            leftSection={<Glyph icon={actionIcons.resume} />}
            disabled={resuming}
            onClick={() => {
              setResuming(true);
              void onResume(stop.component).then(() => setResuming(false));
            }}
          >
            続ける
          </Button>
        </Group>
        {stack.state === "loading" ? <Loading>スタックを取得中</Loading> : null}
        {stack.state === "failed" ? <Alert color="danger">{stack.message}</Alert> : null}
        {stack.state === "loaded" && stack.running ? (
          <EmptyState kind="reason">
            {stop.component} はスタックを読む前に動き出したので、この止まりのスタックと値は読めませんでした
          </EmptyState>
        ) : null}
        {stack.state === "loaded" && !stack.running ? (
          <StackFrames
            label={`${stop.component} のスタック`}
            frames={stack.frames}
            values={stack.values}
            load={load}
            component={stop.component}
          />
        ) : null}
      </Stack>
    </Paper>
  );
}

function BreakpointListView({
  list,
  onClear,
}: {
  list: ReturnType<typeof useBreakpoints>["list"];
  onClear: (id: string) => Promise<boolean>;
}) {
  switch (list.state) {
    case "loading":
      return <Loading>ブレークポイントの一覧を取得中</Loading>;
    case "failed":
      return <Alert color="danger">{list.message}</Alert>;
    case "loaded":
      if (list.breakpoints.length === 0) {
        return <EmptyState>ブレークポイントはまだありません</EmptyState>;
      }
      return (
        <Paper withBorder radius="sm">
          <Box component="ul" aria-label="置いたブレークポイント" m={0} p={0} style={{ listStyle: "none" }}>
            {list.breakpoints.map((b, i) => (
              <Box
                component="li"
                key={b.id}
                aria-label={`ブレークポイント ${b.id}`}
                px="sm"
                py="xs"
                style={i > 0 ? { borderTop: "1px solid var(--mantine-color-default-border)" } : undefined}
              >
                <Stack gap={4}>
                  <Group justify="space-between" gap="xs" wrap="nowrap">
                    <Group gap="xs" wrap="nowrap" style={{ minWidth: 0 }}>
                      <StateBadge breakpoint={b} />
                      <Text size="sm" style={{ minWidth: 0 }}>
                        {b.component}: <Code style={{ overflowWrap: "anywhere" }}>{describeLocation(b.location)}</Code>
                      </Text>
                    </Group>
                    <Button
                      leftSection={<Glyph icon={actionIcons.detach} />}
                      color="danger"
                      variant="light"
                      aria-label={`ブレークポイント ${b.id} を外す`}
                      onClick={() => void onClear(b.id)}
                    >
                      外す
                    </Button>
                  </Group>
                  <StateNote breakpoint={b} />
                  <OverlapNote breakpoint={b} />
                </Stack>
              </Box>
            ))}
          </Box>
        </Paper>
      );
  }
}

/** ブレークポイントの状態（準備中、設定済み、失敗）。状態を返さないバックエンドでは何も出さない。 */
function StateBadge({ breakpoint }: { breakpoint: Breakpoint }) {
  const view = breakpointStateView(breakpoint);
  const icon = breakpointStateIcon(breakpoint.state);
  return view ? (
    <Badge
      leftSection={icon ? <Glyph icon={icon} size="small" /> : null}
      variant="light"
      color={view.color}
      aria-label={`ブレークポイント ${breakpoint.id} の状態`}
      style={{ flexShrink: 0 }}
    >
      {view.label}
    </Badge>
  ) : null;
}

/** 準備中と失敗のブレークポイントの説明。失敗は置けなかった理由を出す。 */
function StateNote({ breakpoint }: { breakpoint: Breakpoint }) {
  const view = breakpointStateView(breakpoint);
  if (!view?.detail) {
    return null;
  }
  return view.color === "danger" ? (
    <Alert color="danger" role="note" aria-label={`ブレークポイント ${breakpoint.id} の状態の説明`}>
      {view.detail}
    </Alert>
  ) : (
    <Text size="xs" c="dimmed" aria-label={`ブレークポイント ${breakpoint.id} の状態の説明`}>
      {view.detail}
    </Text>
  );
}

/** 観測する箇所と同じ行に置いたブレークポイントの知らせ（止まらないので1行ずらしてもらう）。重ならなければ何も出さない。 */
function OverlapNote({ breakpoint }: { breakpoint: Breakpoint }) {
  const notice = overlapNotice(breakpoint);
  return notice ? (
    <Alert color="warning" role="note" aria-label={`ブレークポイント ${breakpoint.id} の知らせ`}>
      {notice}
    </Alert>
  ) : null;
}
