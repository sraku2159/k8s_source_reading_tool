import { Code, Stack, Text } from "@mantine/core";
import type { CompileError } from "./compileErrors";

/** 出すコンパイルエラーの数。残りはビルドのログで見る。 */
const maxShown = 10;

/** コンパイルエラーを、ファイルと行を先に、1つずつ出す。なければ何も出さない。 */
export function CompileErrorList({ errors }: { errors: readonly CompileError[] }) {
  if (errors.length === 0) {
    return null;
  }
  const rest = errors.length - maxShown;
  return (
    <Stack gap={4}>
      <Text size="sm" fw={600}>
        コンパイルエラー（{errors.length} 件）
      </Text>
      <Stack component="ul" gap={4} m={0} pl="md" aria-label="コンパイルエラー">
        {errors.slice(0, maxShown).map(({ place, message }, i) => (
          <li key={i}>
            <Code style={{ overflowWrap: "anywhere" }}>{place}</Code>{" "}
            <Text component="span" size="sm" style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
              {message}
            </Text>
          </li>
        ))}
      </Stack>
      {rest > 0 ? <Text size="sm">残りの {rest} 件は、ビルドのログにあります。</Text> : null}
    </Stack>
  );
}
