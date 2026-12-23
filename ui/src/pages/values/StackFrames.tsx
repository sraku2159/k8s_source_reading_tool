import { Box, Button, Code, Paper, Text } from "@mantine/core";
import { useState } from "react";
import type { Frame, FrameValues } from "../../gen/common/v1/common_pb";
import { DisclosureGlyph } from "../../ui/Glyph";
import { FrameSource } from "../source/FrameSource";
import { shortFunction } from "../../api/functionName";
import { FrameVariables, type LoadValue } from "./ValueTree";

/** フレームの関数と位置の1行（関数は短い名前で、完全な名前は title に出す）。 */
export function FramePosition({ frame }: { frame: Frame | undefined }) {
  const name = shortFunction(frame?.function ?? "") || "（名前の分からない関数）";
  return (
    <>
      <Code fw={600} title={frame?.function} style={{ overflowWrap: "anywhere" }}>
        {name}
      </Code>
      {frame?.file ? (
        <Text span size="xs" c="dimmed" ff="monospace" style={{ overflowWrap: "anywhere" }}>
          {` ${frame.file}:${frame.line}`}
        </Text>
      ) : null}
    </>
  );
}

/**
 * 止まったところやダンプの中の、1つの goroutine のスタック。frames は止まった関数から呼び出し元へ順に並び、
 * values は同じ順の各フレームの引数とローカル変数。変数のあるフレームは、開いて変数の一覧を出す。component を渡すと、
 * 各フレームからそのコンポーネントのソースコードを開ける。
 */
export function StackFrames({
  label,
  frames,
  values,
  load,
  component,
}: {
  label: string;
  frames: readonly Frame[];
  values: readonly FrameValues[];
  load?: LoadValue;
  component?: string;
}) {
  return (
    <Box component="ol" aria-label={label} m={0} pl="xl">
      {frames.map((frame, i) => (
        <FrameItem key={i} frame={frame} values={values[i]} load={load} component={component} />
      ))}
    </Box>
  );
}

function FrameItem({
  frame,
  values,
  load,
  component,
}: {
  frame: Frame;
  values: FrameValues | undefined;
  load?: LoadValue;
  component?: string;
}) {
  const [open, setOpen] = useState(false);
  const name = shortFunction(frame.function) || "（名前の分からない関数）";
  const hasValues = values !== undefined && values.args.length + values.locals.length > 0;
  return (
    <Box component="li" py={4} style={{ borderBottom: "1px solid var(--mantine-color-default-border)" }}>
      <FramePosition frame={frame} />
      <FrameSource component={component} name={name} file={frame.file} line={frame.line} />
      {hasValues ? (
        <>
          {" "}
          <Button
            size="compact-xs"
            variant="subtle"
            aria-expanded={open}
            aria-label={`${name} の引数とローカル変数`}
            onClick={() => setOpen((o) => !o)}
            leftSection={<DisclosureGlyph open={open} size="small" />}
          >
            引数とローカル変数
          </Button>
          {open ? (
            <Paper bg="var(--mantine-color-neutral-light)" p="xs" mt={4} radius="sm">
              <FrameVariables values={values} load={load} />
            </Paper>
          ) : null}
        </>
      ) : null}
    </Box>
  );
}
