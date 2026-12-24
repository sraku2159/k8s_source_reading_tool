import { Button, Code, Group, Stack, Text } from "@mantine/core";
import { useState } from "react";
import { shortFunction } from "../../api/functionName";
import { formatClock } from "../../api/timestamp";
import { actionIcons } from "../../ui/icons";
import { Glyph } from "../../ui/Glyph";
import type { StopCode } from "../breakpoint/stopCode";
import { definitionAt } from "./definitionView";
import { ReadSource } from "./ReadSource";
import { popLocation, pushLocation, startStack } from "./sourceReading";

/**
 * ブレークポイントで止まったところのソース。読む画面の本文に、今のステップのソースの代わりに出す。何のコードかを上に出し、
 * 「ステップのコードに戻る」で元のソースに戻る。動いているコンポーネントのコードなので、トレースを記録したときの
 * ソースでなく、最後のビルドのソースを出す（SourceTraceContext で囲まない）。定義は同じ場所に開き、「前の位置に戻る」で
 * 戻る。別の関数を選んだら key で作り直す。
 */
export function StopSource({
  code,
  wrap,
  onWrap,
  onLeave,
}: {
  code: StopCode;
  wrap: boolean;
  onWrap: (wrap: boolean) => void;
  onLeave: () => void;
}) {
  const [stack, setStack] = useState(() => startStack({ file: code.file, line: code.line }));
  return (
    <Stack component="section" aria-label="止まったところのソース" gap="xs" pr="xs" h="100%">
      <Group justify="space-between" gap="xs">
        <Text size="sm" style={{ overflowWrap: "anywhere" }} aria-label="表示しているコード">
          <Text span inherit fw={500}>
            {code.component}
          </Text>{" "}
          が{code.time ? ` ${formatClock(code.time)} に` : ""}止まったときのスタックの{" "}
          <Code>{shortFunction(code.function)}</Code> を表示しています
        </Text>
        <Button
          leftSection={<Glyph icon={actionIcons.back} />}
          size="compact-sm"
          variant="default"
          onClick={onLeave}
          title="このステップで読んでいた場所に戻る"
        >
          ステップのコードに戻る
        </Button>
      </Group>
      <ReadSource
        place="stop"
        component={code.component}
        stack={stack}
        onBack={() => setStack(popLocation)}
        wrap={wrap}
        onWrap={onWrap}
        onOpen={(link) => {
          const location = definitionAt(code.component, link);
          if (location) {
            setStack((s) => pushLocation(s, { file: location.path, line: location.line }));
          }
        }}
      />
    </Stack>
  );
}
