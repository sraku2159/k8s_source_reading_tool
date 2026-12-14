import { Alert, Badge, Box, Button, Code, Group, Paper, Stack, Text, TextInput } from "@mantine/core";
import { useCallback, useState } from "react";
import { Loading } from "../component/Loading";
import type { SnapshotGoroutine } from "../../gen/ui/v1/ui_pb";
import { shortFunction } from "../trace/stepFlow";
import { ExpandToggle } from "../values/ExpandToggle";
import { FramePosition, StackFrames } from "../values/StackFrames";
import { type DumpReader, filterGoroutines, goroutineLimit, putFirst } from "./dumpReader";
import { useDumpGoroutines, useDumpStack } from "./useDump";

/**
 * ダンプを取った瞬間の goroutine を並べ、開いた goroutine のスタックと、各フレームの引数とローカル変数を出す。
 * まだ読んでいない値の中身は、ボタンで読む。entry の goroutine（詳しく記録する関数を呼んだ goroutine）があれば、先頭に出して
 * はじめから開いておく。ダンプを替えるときは key に reader.key を渡して作り直す（絞り込みと開いた状態を捨てるため）。
 */
export function DumpGoroutines({ reader, entry }: { reader: DumpReader; entry?: bigint }) {
  const goroutines = useDumpGoroutines(reader);
  const [query, setQuery] = useState("");
  switch (goroutines.state) {
    case "loading":
      return <Loading>ダンプを開いて goroutine の一覧を取得中です。初めて開くときは時間がかかることがあります</Loading>;
    case "failed":
      return <Alert color="danger">{goroutines.message}</Alert>;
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
              <GoroutineItem key={g.id.toString()} goroutine={g} reader={reader} isEntry={g.id === entry} />
            ))}
          </Stack>
        </Stack>
      );
    }
  }
}

function GoroutineItem({
  goroutine,
  reader,
  isEntry,
}: {
  goroutine: SnapshotGoroutine;
  reader: DumpReader;
  isEntry: boolean;
}) {
  const [open, setOpen] = useState(isEntry);
  const label = `goroutine ${goroutine.id.toString()}`;
  return (
    <Paper component="li" aria-label={label} withBorder p="xs" radius="sm">
      <Group gap="xs" wrap="nowrap" align="flex-start">
        <ExpandToggle open={open} label={`${label} を開く`} onToggle={() => setOpen((o) => !o)} />
        <Stack gap={2} style={{ minWidth: 0, flex: 1 }}>
          <Group gap="xs">
            <Text size="sm" fw={600}>
              {label}
            </Text>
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
      </Group>
      {open ? (
        <Box mt="xs">
          <StackView reader={reader} goroutine={goroutine.id} />
        </Box>
      ) : null}
    </Paper>
  );
}

function StackView({ reader, goroutine }: { reader: DumpReader; goroutine: bigint }) {
  const [tick, setTick] = useState(0);
  const stack = useDumpStack(reader, goroutine, tick);
  const load = useCallback((ref: string) => reader.loadValue(ref), [reader]);
  switch (stack.state) {
    case "loading":
      return <Loading>スタックを取得中</Loading>;
    case "failed":
      return <Alert color="danger">{stack.message}</Alert>;
    case "loaded":
      return (
        <Stack gap="xs">
          <StackFrames
            key={tick}
            label={`goroutine ${goroutine.toString()} のスタック`}
            frames={stack.frames}
            values={stack.values}
            load={load}
            component={reader.component}
          />
          {/* フレームの並び（左に xl の余白）と左をそろえる。 */}
          <Group pl="xl">
            <Button variant="default" onClick={() => setTick((t) => t + 1)}>
              スタックを開き直す
            </Button>
          </Group>
        </Stack>
      );
  }
}
