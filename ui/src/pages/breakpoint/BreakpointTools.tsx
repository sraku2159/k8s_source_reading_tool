import { Alert, Anchor, Badge, Box, Button, Code, Group, Paper, Stack, Text, Title } from "@mantine/core";
import { useDisclosure } from "@mantine/hooks";
import { useEffect, useEffectEvent, useState } from "react";
import { Link } from "react-router";
import { findState } from "../../cluster/componentState";
import { useComponentStates } from "../../cluster/useComponentStates";
import type { Breakpoint, BreakpointStopped } from "../../gen/ui/v1/ui_pb";
import { ActionError } from "../../ui/ActionError";
import { AppModal } from "../../ui/AppModal";
import { closeWhenDone } from "../../ui/closeWhenDone";
import { EmptyState } from "../../ui/EmptyState";
import { ErrorDetail } from "../../ui/ErrorDetail";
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
import { ParsedForm } from "../../ui/ParsedForm";
import { useParsedForm } from "../../ui/useParsedForm";
import { Loading } from "../../ui/Loading";
import { goalsUrl } from "../goal/goals";
import { ComponentListError, ComponentSelect, useComponentChoice } from "../overview/ComponentSelect";
import { framePlace } from "../../api/sourceFile";
import { formatClock } from "../../api/timestamp";
import { initialFrame, withFrame } from "../values/stackView";
import { StackFrames } from "../values/StackFrames";
import { useStackViews, type StackViews } from "../values/useStackViews";
import { stoppedFrame, type StopCodeControls } from "./stopCode";
import { FailureAlert } from "../../ui/FailureAlert";

/**
 * ブレークポイントを置いて使う部品。ブレークポイントのページと、読む画面とゴールのページの横のパネルの「ブレークポイント」タブで使う。
 * 「ブレークポイントを置く」を押すとモーダルが開き、コンポーネントを選んで関数か「ファイル:行」に置く。置けたらモーダルを
 * 閉じる。置くことは読む前の準備の補足的な操作で、入力が狭い横のパネルで折り返して止まったところを押し下げないよう、
 * モーダルにする（docs/decisions/0023-goal-driven-reading.md の 7）。止まったところのスタックと引数・ローカル変数、
 * 置いたものの一覧はパネルに出し、続きの実行と外すこともパネルでする。
 * 止まったことと動き出したことはイベントで届くので、ほかの画面で止まっても、開けばここに出る。
 * code を渡すと、スタックで選んだ関数のコードをパネルの中でなく本文に出す（読む画面）。code.opening の止まりは、スタックを読み終えたら、
 * 止まった行のコードを自動で出す。views を渡すと、スタックの見方
 * （選んだ関数、開いた変数）をタブの外に覚え、タブを移って戻っても残す。
 */
export function BreakpointTools({ code, views }: { code?: StopCodeControls; views?: StackViews }) {
  const ownViews = useStackViews();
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
        <ActionError failure={actionError} />
      </AppModal>
      {/* モーダルを開いているあいだは、失敗をモーダルの中に出す。 */}
      {adding ? null : <ActionError failure={actionError} />}
      <StopsSection
        stops={sortedStops(stops)}
        breakpoints={breakpoints}
        onResume={resume}
        code={code}
        views={views ?? ownViews}
      />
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
  const form = useParsedForm(
    (t) => {
      const parsed = parseLocation(t);
      return parsed.ok ? { ok: true, value: parsed.location } : parsed;
    },
    (location) => onSet(selected, location),
  );

  return (
    <ParsedForm
      form={form}
      name="ブレークポイントを置く"
      input={{
        label: "位置",
        placeholder: "関数の名前か ファイル:行（例: pkg/controller/deployment/deployment_controller.go:590）",
        errorName: "位置の指定のエラー",
      }}
      submit={{ label: "置く", icon: actionIcons.placeBreakpoint, disabled: selected === "" }}
      footer={<ComponentListError choice={choice} />}
    >
      <ComponentSelect choice={choice} />
      {notRunning ? (
        <Alert color="info" role="note" aria-label="動いていないコンポーネントの案内">
          {notRunning}{" "}
          <Anchor component={Link} to={goalsUrl()} viewTransition inherit>
            ゴールの一覧
          </Anchor>
        </Alert>
      ) : null}
    </ParsedForm>
  );
}

interface StopProps {
  breakpoints: readonly Breakpoint[];
  onResume: (component: string) => Promise<boolean>;
  code: StopCodeControls | undefined;
  views: StackViews;
}

function StopsSection({ stops, ...rest }: StopProps & { stops: readonly BreakpointStopped[] }) {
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
        <StopItem key={stopKey(s)} stop={s} {...rest} />
      ))}
    </Stack>
  );
}

function StopItem({ stop, breakpoints, onResume, code, views }: StopProps & { stop: BreakpointStopped }) {
  const [resuming, setResuming] = useState(false);
  const key = stopKey(stop);
  const stack = useBreakpointStack(stop.component, key);
  // 値の参照は1回の止まりのあいだだけ使えるので、見方は止まりごとに持つ。
  const controls = views.of(key);
  const load = useLoadBreakpointValue(stop.component);
  const frames = stack.state === "loaded" ? stack.frames : [];
  const selected = controls.view.frame ?? (stack.state === "loaded" ? initialFrame(stack.values) : 0);
  const select = (index: number) => {
    controls.update((view) => withFrame(view, index));
    const frame = frames[index];
    if (!frame || framePlace(frame) !== "file") {
      code?.close(key);
      return;
    }
    code?.show({
      stop: key,
      component: stop.component,
      time: stop.time,
      frame: index,
      function: frame.function,
      file: frame.file,
      line: Number(frame.line),
    });
  };
  // 自動で開く止まりなら、スタックを読み終えたところで、止まった行のある関数を選ぶ。
  const ready = code?.opening === key && stack.state !== "loading";
  const openStopped = useEffectEvent(() => {
    const index = stoppedFrame(frames);
    if (index === undefined) {
      code?.openFailed();
    } else {
      select(index);
    }
  });
  useEffect(() => {
    if (ready) {
      openStopped();
    }
  }, [ready]);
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
              void onResume(stop.component).then((ok) => {
                setResuming(false);
                if (ok) {
                  code?.leave(key);
                }
              });
            }}
          >
            続ける
          </Button>
        </Group>
        {stack.state === "loading" ? <Loading>スタックを取得中</Loading> : null}
        {stack.state === "failed" ? <FailureAlert failure={stack.failure} /> : null}
        {stack.state === "loaded" && stack.running ? (
          <EmptyState kind="reason">
            スタックを読む前に {stop.component}{" "}
            の実行が再開されたので、ここで止まったときのスタックと値は読めませんでした
          </EmptyState>
        ) : null}
        {stack.state === "loaded" && !stack.running ? (
          <StackFrames
            label={`${stop.component} のスタック`}
            frames={frames}
            values={stack.values}
            selected={selected}
            onSelect={select}
            code={
              code
                ? { place: "main", shown: code.shown?.stop === key && code.shown.frame === selected }
                : { place: "inline", component: stop.component }
            }
            controls={controls}
            load={load}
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
      return <FailureAlert failure={list.failure} />;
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
      <ErrorDetail text={breakpoint.error} />
    </Alert>
  ) : (
    <Text size="xs" c="dimmed" aria-label={`ブレークポイント ${breakpoint.id} の状態の説明`}>
      {view.detail}
    </Text>
  );
}

/** 観測する箇所と同じ行に置いたブレークポイントの通知（止まらないので1行ずらしてもらう）。重ならなければ何も出さない。 */
function OverlapNote({ breakpoint }: { breakpoint: Breakpoint }) {
  const notice = overlapNotice(breakpoint);
  return notice ? (
    <Alert color="warning" role="note" aria-label={`ブレークポイント ${breakpoint.id} の通知`}>
      {notice}
    </Alert>
  ) : null;
}
