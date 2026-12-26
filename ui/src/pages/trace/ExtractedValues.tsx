import { Code, Stack, Text } from "@mantine/core";
import type { Step } from "../../gen/trace/v1/trace_pb";
import { extractedRows } from "./extractedRows";
import { StepSection } from "./StepParts";

/** ステップで取り出した値の一覧。何の値か、定義での名前、値、読み方を出す。値がなければ、ないことを出す。 */
export function ExtractedValues({ step }: { step: Step }) {
  const rows = extractedRows(step.extracted);
  return (
    <StepSection label="取り出した値">
      {rows.length === 0 ? (
        <Text size="sm">
          このステップには、取り出した値が記録されていません。値を取り出さない定義で観測したか、取り出した値を保存しない古いバージョンのこのツールで記録しています。
        </Text>
      ) : (
        <>
          <Text size="sm" c="dimmed">
            この箇所を観測したときに、引数や変数から読んだ値です。ほかの関数で読んだ値には、その関数を書いています。
          </Text>
          <Stack component="ul" aria-label="取り出した値" gap={2} m={0} pl="md">
            {rows.map((row) => (
              <Text component="li" size="sm" key={row.name} style={{ overflowWrap: "anywhere" }}>
                {row.label && row.label !== row.name ? `${row.label}（${row.name}）` : row.name}:{" "}
                {row.value === undefined ? "空の文字列か、読めなかった値です" : <Code>{row.value}</Code>}
                {row.note ? (
                  <Text span inherit c="dimmed">
                    {" "}
                    {row.note}
                  </Text>
                ) : null}
              </Text>
            ))}
          </Stack>
        </>
      )}
    </StepSection>
  );
}
