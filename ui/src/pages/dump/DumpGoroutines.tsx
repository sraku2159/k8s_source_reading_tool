import { Badge, Box, Button, Code, Group, Paper, Stack, Text, TextInput, UnstyledButton } from "@mantine/core";
import { useCallback, useState, type ReactNode } from "react";
import { useSearchParams } from "react-router";
import { Glyph } from "../../ui/Glyph";
import { SidePanelLayout } from "../../ui/SidePanelLayout";
import { actionIcons } from "../../ui/icons";
import { Loading } from "../../ui/Loading";
import type { SnapshotGoroutine } from "../../gen/ui/v1/ui_pb";
import { shortFunction } from "../../api/functionName";
import { initialFrame, withFrame } from "../values/stackView";
import { FramePosition, StackFrames } from "../values/StackFrames";
import { useStackViews } from "../values/useStackViews";
import {
  type DumpReader,
  filterGoroutines,
  goroutineLimit,
  goroutineParam,
  parseGoroutine,
  putFirst,
} from "./dumpReader";
import { useDumpGoroutines, useDumpStack } from "./useDump";
import { FailureAlert } from "../../ui/FailureAlert";

/**
 * ダンプを取った瞬間の goroutine を左に並べ、選んだ goroutine のスタックと、各フレームの引数とローカル変数を右のパネルに
 * 出す（docs/decisions/0022-ui-goal-motion-look.md の「画面ごとの分け方」、0028 の「置き場所」）。右のパネルは開いたままで、
 * 幅を変えられる。選んだ goroutine は URL のクエリ（goroutine）に持つ。まだ読んでいない値の中身は、ボタンで読む。
 * entry の goroutine（詳しく記録する関数を呼んだ goroutine）があれば、先頭に出し、クエリがないときは右に出しておく。
 * header はページの見出しなど、左の一覧の上に出すもの。ダンプを替えるときは key に reader.key を渡して作り直す
 * （絞り込みを捨てるため）。
 */
export function DumpGoroutines({ reader, entry, header }: { reader: DumpReader; entry?: bigint; header: ReactNode }) {
  const [params, setParams] = useSearchParams();
  const selected = parseGoroutine(params.get(goroutineParam), entry);
  const select = (id: bigint) =>
    setParams((p) => {
      const next = new URLSearchParams(p);
      next.set(goroutineParam, id.toString());
      return next;
    });
  return (
    <SidePanelLayout
      id="dump"
      main={
        <Stack component="section" gap="md" pr="xs">
          {header}
          <GoroutineList reader={reader} entry={entry} selected={selected} onSelect={select} />
        </Stack>
      }
      side={
        <Box component="aside" aria-label="スタック" pl="xs">
          {selected === undefined ? (
            <Text size="sm" c="dimmed">
              goroutine を選ぶと、ここにスタックと引数・ローカル変数を出します。
            </Text>
          ) : (
            // goroutine を替えたら、開き直した回数を捨てる。
            <StackView key={selected.toString()} reader={reader} goroutine={selected} />
          )}
        </Box>
      }
    />
  );
}

function GoroutineList({
  reader,
  entry,
  selected,
  onSelect,
}: {
  reader: DumpReader;
  entry: bigint | undefined;
  selected: bigint | undefined;
  onSelect: (id: bigint) => void;
}) {
  const goroutines = useDumpGoroutines(reader);
  const [query, setQuery] = useState("");
  switch (goroutines.state) {
    case "loading":
      return <Loading>ダンプを開いて goroutine の一覧を取得中です。初めて開くときは時間がかかることがあります</Loading>;
    case "failed":
      return <FailureAlert failure={goroutines.failure} />;
    case "loaded": {
      const matched = putFirst(filterGoroutines(goroutines.goroutines, query), entry);
      const shown = matched.slice(0, goroutineLimit);
      return (
        <Stack gap="sm">
          <Group gap="md" align="flex-end">
            <TextInput
              type="search"
              label="絞り込み"
              size="xs"
              w={320}
              value={query}
              placeholder="関数名、ファイル、ID"
              onChange={(e) => setQuery(e.currentTarget.value)}
            />
            <Text size="sm" c="dimmed" aria-label="goroutine の数">
              {query.trim() === ""
                ? `goroutine は ${goroutines.goroutines.length} 個です`
                : `${goroutines.goroutines.length} 個のうち ${matched.length} 個が一致しました`}
              {matched.length > shown.length ? `。先頭の ${shown.length} 個を出しています。絞り込んでください` : ""}
            </Text>
          </Group>
          <Stack component="ol" aria-label="goroutine" gap="xs" m={0} p={0} style={{ listStyle: "none" }}>
            {shown.map((g) => (
              <GoroutineItem
                key={g.id.toString()}
                goroutine={g}
                isEntry={g.id === entry}
                selected={g.id === selected}
                onSelect={() => onSelect(g.id)}
              />
            ))}
          </Stack>
        </Stack>
      );
    }
  }
}

/** 選んだ goroutine の行の背景（0028 の「色」: 選んでいる行はアクセントの薄い色）。 */
const selectedRow = { background: "var(--mantine-color-accent-light)" };

function GoroutineItem({
  goroutine,
  isEntry,
  selected,
  onSelect,
}: {
  goroutine: SnapshotGoroutine;
  isEntry: boolean;
  selected: boolean;
  onSelect: () => void;
}) {
  const label = `goroutine ${goroutine.id.toString()}`;
  return (
    <Paper component="li" aria-label={label} withBorder p="xs" radius="sm" style={selected ? selectedRow : undefined}>
      <Stack gap={2} style={{ minWidth: 0 }}>
        <Group gap="xs">
          <UnstyledButton aria-label={`${label} を開く`} aria-pressed={selected} onClick={onSelect}>
            <Text size="sm" fw={600} c="accent">
              {label}
            </Text>
          </UnstyledButton>
          {isEntry ? (
            <Badge size="sm" variant="light" color="tag">
              この関数を呼んだ goroutine
            </Badge>
          ) : null}
        </Group>
        <Box>
          <FramePosition frame={goroutine.current} />
        </Box>
        {goroutine.start ? (
          <Text size="xs" c="dimmed">
            goroutine を始めた関数{" "}
            <Code title={goroutine.start} style={{ overflowWrap: "anywhere" }}>
              {shortFunction(goroutine.start)}
            </Code>
          </Text>
        ) : null}
      </Stack>
    </Paper>
  );
}

function StackView({ reader, goroutine }: { reader: DumpReader; goroutine: bigint }) {
  const [tick, setTick] = useState(0);
  const stack = useDumpStack(reader, goroutine, tick);
  const load = useCallback((ref: string) => reader.loadValue(ref), [reader]);
  // 開き直すと前の値の参照が使えなくなるので、見方は開き直すごとに新しくする。
  const controls = useStackViews().of(tick.toString());
  const label = `goroutine ${goroutine.toString()} のスタック`;
  return (
    <Stack gap="xs">
      <Text size="sm" fw={600}>
        {label}
      </Text>
      {stack.state === "loading" ? <Loading>スタックを取得中</Loading> : null}
      {stack.state === "failed" ? <FailureAlert failure={stack.failure} /> : null}
      {stack.state === "loaded" ? (
        <>
          <StackFrames
            key={tick}
            label={label}
            frames={stack.frames}
            values={stack.values}
            selected={controls.view.frame ?? initialFrame(stack.values)}
            onSelect={(index) => controls.update((view) => withFrame(view, index))}
            code={{ place: "inline", component: reader.component }}
            controls={controls}
            load={load}
          />
          <Group>
            <Button
              leftSection={<Glyph icon={actionIcons.reload} />}
              variant="default"
              onClick={() => setTick((t) => t + 1)}
            >
              スタックを開き直す
            </Button>
          </Group>
        </>
      ) : null}
    </Stack>
  );
}
