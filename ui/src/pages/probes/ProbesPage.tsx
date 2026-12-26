import { Code } from "@connectrpc/connect";
import { Stack, Text, Title } from "@mantine/core";
import { useCallback } from "react";
import { useParams, useSearchParams } from "react-router";
import { useApi } from "../../api/ApiProvider";
import { failureNotice } from "../../api/failure";
import { useFetched } from "../../api/loadable";
import { Loading } from "../../ui/Loading";
import { parseLine } from "../component/code";
import { emptyProbeForm, type ProbeForm } from "./probes";
import { ProbeTools } from "./ProbeTools";
import { FailureText } from "../../ui/FailureAlert";

/**
 * コンポーネントの観測する箇所のページ（#399）。中身は読む画面の横のパネルの「観測する箇所」タブと同じ部品（ProbeTools）。
 * ?file=&line= で開くと、その行を観測する定義を、行を含む関数の名前まで入れて、書き始めた状態で開く。
 */
export function ProbesPage() {
  const { component = "" } = useParams();
  const [params] = useSearchParams();
  const file = params.get("file") ?? "";
  const line = params.get("line") ?? "";
  return (
    <Stack component="section" gap="sm">
      <Title order={2} size="h3">
        観測する箇所
      </Title>
      {file !== "" && line !== "" ? (
        <LineProbeTools key={`${component}\n${file}\n${line}`} component={component} file={file} line={line} />
      ) : (
        <ProbeTools key={component} component={component} />
      )}
    </Stack>
  );
}

/** file の line 行目を観測する定義を書き始めた ProbeTools。行を含む関数を調べてから出す。分からなければ、関数は空けておく。 */
function LineProbeTools({ component, file, line }: { component: string; file: string; line: string }) {
  const { sources } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      sources
        .getLineFunction({ component, path: file, line: BigInt(parseLine(line)) }, { signal })
        .then((res) => ({ name: res.function })),
    [sources, component, file, line],
  );
  const found = useFetched(`${component}\n${file}\n${line}`, fetch, functionFailure);
  if (found.state === "loading") {
    return <Loading>{`${file} の ${line} 行目を含む関数を調べています。`}</Loading>;
  }
  const initial: ProbeForm = {
    ...emptyProbeForm(),
    point: "line",
    file,
    line,
    function: found.state === "loaded" ? found.name : "",
  };
  return (
    <>
      {found.state === "failed" ? (
        <Text component="div" size="sm">
          <FailureText failure={found.failure} />
        </Text>
      ) : null}
      <ProbeTools component={component} initial={initial} />
    </>
  );
}

const functionFailure = (err: unknown) =>
  failureNotice("行を含む関数の読み取り", err, {
    [Code.NotFound]: "この行を含む関数が分からないので、関数の名前を入れてください",
  });
