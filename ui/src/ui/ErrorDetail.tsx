import { Code, Text } from "@mantine/core";

/**
 * 元の誤りの文（英語）。理由は日本語の文で別に出し、原因を詳しく調べるときだけ開いて見られるように、はじめは閉じておく。
 * 空なら何も出さない。
 */
export function ErrorDetail({ text }: { text: string }) {
  if (text === "") {
    return null;
  }
  return (
    <details>
      <Text component="summary" size="sm" c="dimmed" style={{ cursor: "pointer" }}>
        元の誤りを見る
      </Text>
      <Code block style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
        {text}
      </Code>
    </details>
  );
}
