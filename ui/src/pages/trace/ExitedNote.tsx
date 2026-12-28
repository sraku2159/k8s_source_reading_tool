import { Alert, Text } from "@mantine/core";
import { isLeftOut, type RestartMarkRow } from "./traceView";

/**
 * 記録を始めたときにプロセスが終わっていたので、飛ばして記録を始めたコンポーネント（Header.exited）。ステップがないことを
 * 「何もしなかった」と読まないように、トレースのページの並びの前に出す。記録の途中に起動し直して、そこから記録したものは、そのことも
 * 書く。飛ばしたコンポーネントがなければ何も出さない。
 */
export function ExitedNote({ exited, restarts }: { exited: readonly string[]; restarts: readonly RestartMarkRow[] }) {
  if (exited.length === 0) {
    return null;
  }
  const joined = exited.filter((c) => restarts.some((m) => m.component === c && !isLeftOut(m)));
  const missing = exited.filter((c) => !joined.includes(c));
  return (
    <Alert color="warning" title="記録を始めたときに終わっていたコンポーネントがあります">
      <Text size="sm">
        記録を始めたとき、{exited.join("、")} のプロセスは終わっていたので、飛ばして記録を始めました。
      </Text>
      {missing.length > 0 ? (
        <Text size="sm" mt="xs">
          {missing.join("、")}{" "}
          のステップは、このトレースに入っていません。ステップがなくても、ふだん何もしないという意味ではありません。このコンポーネントの処理も見るには、クラスタを起動し直してから、もう一度記録してください。
        </Text>
      ) : null}
      {joined.length > 0 ? (
        <Text size="sm" mt="xs">
          {joined.join("、")} は記録の途中に起動し直したので、そのあとのステップは入っています。
        </Text>
      ) : null}
    </Alert>
  );
}

/**
 * 記録の途中に、飛ばしたコンポーネントを1行で知らせる。記録の操作と送信の結果に出す。なければ何も出さない。
 * 途中で起動し直して記録に入ったかは GetRecording では分からないので、始めたときのことだけを書く。
 */
export function ExitedLine({ exited }: { exited: readonly string[] }) {
  return exited.length === 0 ? null : (
    <Text size="sm">
      記録を始めたとき、{exited.join("、")} のプロセスは終わっていたので、飛ばして記録を始めました。
    </Text>
  );
}
