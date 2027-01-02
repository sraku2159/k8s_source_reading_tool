import { Text } from "@mantine/core";
import type { LineMeaning } from "./recordedPoint";

/** ソースコードの色の付いた行が何を表すかの説明。コードのすぐ上に出す。 */
export function LineMeaningNote({ meaning }: { meaning: LineMeaning }) {
  return (
    <Text size="sm" role="note" aria-label="色の付いた行が表すもの" style={{ overflowWrap: "anywhere" }}>
      <Text span inherit fw={500}>
        {meaning.title}
      </Text>{" "}
      <Text span inherit c="dimmed">
        {meaning.detail}
      </Text>
    </Text>
  );
}
