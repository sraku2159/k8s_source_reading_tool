import { Stack, Title } from "@mantine/core";
import { useParams, useSearchParams } from "react-router";
import { emptyProbeForm, type ProbeForm } from "./probes";
import { ProbeTools } from "./ProbeTools";

/**
 * コンポーネントの観測する箇所のページ（#399）。中身は読む画面の横のパネルの「観測する箇所」タブと同じ部品（ProbeTools）。
 * ?file=&line= で開くと、その行を観測する定義を書き始めた状態で開く。
 */
export function ProbesPage() {
  const { component = "" } = useParams();
  const [params] = useSearchParams();
  return (
    <Stack component="section" gap="sm">
      <Title order={2} size="h3">
        観測する箇所
      </Title>
      <ProbeTools key={component} component={component} initial={initialForm(params)} />
    </Stack>
  );
}

/** ?file=&line= があれば、その行を観測する定義を書き始めたフォームにする。 */
function initialForm(params: URLSearchParams): ProbeForm {
  const file = params.get("file");
  const line = params.get("line");
  return file && line ? { ...emptyProbeForm(), point: "line", file, line } : emptyProbeForm();
}
