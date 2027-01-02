import { Anchor, Code, Paper, Stack, Text, Title } from "@mantine/core";
import { type ReactNode, useEffect } from "react";
import { Link } from "react-router";
import { HistoryDownloads } from "../../cluster/HistoryDownloads";
import { useOperationLog } from "../../cluster/useOperationLog";
import type { FeatureGate, KEP, TraceSource } from "../../gen/ui/v1/ui_pb";
import { Loading } from "../../ui/Loading";
import { probeLineLink } from "../probes/probes";
import { describeGate, kepName, mergedDay, pullRequestName } from "./lineDetailLabels";
import { useLineDetails, type LineInfo, type Part } from "./useLineDetails";
import { FailureAlert } from "../../ui/FailureAlert";

/**
 * ソースコードで選んだ行の周辺情報。その行で判定している feature gate（参照先でのデフォルト値、ステージ、KEP）と、
 * その行を変更した PR の履歴（PR に書かれた KEP つき）を出す。その行を観測する箇所に足すページへのリンクも出す。
 * traceSource（OpenSourceResponse.trace_source）が最後のビルドと違うソースなら、観測する箇所に足すときに行番号が合わないことを
 * 書く。行ごとに key で作り直す。
 */
export function LineDetails({
  component,
  path,
  line,
  traceSource,
}: {
  component: string;
  path: string;
  line: number;
  traceSource?: TraceSource;
}) {
  const { info, reloadInfo, gates } = useLineDetails(component, path, line);
  return (
    <Paper component="section" aria-label={`${line} 行目について`} withBorder p="sm" radius="sm">
      <Stack gap="xs">
        <Title order={4}>{line} 行目について</Title>
        <Text size="sm">
          <Anchor component={Link} to={probeLineLink(component, path, line)} inherit>
            この行を観測する箇所に足す
          </Anchor>
          {traceSource?.match === "different"
            ? "（行番号はトレースを記録したときのソースのものです。観測する箇所は最後のビルドのソースに置くので、同じ行か確かめてください）"
            : null}
        </Text>
        <GatesPart part={gates} />
        <InfoPart part={info} onHistory={reloadInfo} />
      </Stack>
    </Paper>
  );
}

function GatesPart({ part }: { part: Part<FeatureGate[]> }) {
  switch (part.state) {
    case "loading":
      return <Loading>この行の feature gate を調べています。</Loading>;
    case "failed":
      return <FailureAlert failure={part.failure} />;
    case "loaded":
      if (part.value.length === 0) {
        return null;
      }
      return (
        <DetailList label="この行で判定している feature gate">
          {part.value.map((g) => (
            <li key={g.name}>
              <Code>{g.name}</Code>: {describeGate(g)}
              {g.kep ? (
                <>
                  {" "}
                  <KepLink kep={g.kep} />
                </>
              ) : null}
            </li>
          ))}
        </DetailList>
      );
  }
}

/** 行を変更した PR を読むための履歴が、まだそろっていないことと、ダウンロードの状態。どれかのリポジトリのダウンロードが終わったら onHistory を呼ぶ。 */
function HistoryMissing({ onHistory }: { onHistory: () => void }) {
  const { log, failure } = useOperationLog("");
  // この行のリポジトリがどれかは分からないので、ダウンロード中のリポジトリが変わるたびに確かめる。
  const downloading = log?.histories.map((h) => h.location).join("\n");
  useEffect(() => {
    if (downloading !== undefined) {
      onHistory();
    }
  }, [downloading, onHistory]);
  return (
    <Stack gap={4}>
      <Text size="sm">
        この行を変更した PR
        は、リポジトリの変更履歴をすべてダウンロードすると表示できます。まだ、起動に使ったバージョンのソースコードだけをダウンロードした状態です。
      </Text>
      {downloading === "" ? (
        <Text size="sm">
          {log?.running
            ? "残りの変更履歴のダウンロードは、いまのクラスタの操作が終わると始まります。"
            : "残りの変更履歴のダウンロードは、次にクラスタを起動したあとに始まります。"}
        </Text>
      ) : null}
      {downloading ? <HistoryDownloads histories={log?.histories ?? []} /> : null}
      <FailureAlert failure={failure} />
    </Stack>
  );
}

function InfoPart({ part, onHistory }: { part: Part<LineInfo>; onHistory: () => void }) {
  switch (part.state) {
    case "loading":
      return <Loading>この行を変更した PR を調べています。</Loading>;
    case "failed":
      return <FailureAlert failure={part.failure} />;
    case "loaded": {
      if (part.value === "historyMissing") {
        return <HistoryMissing onHistory={onHistory} />;
      }
      const { pullRequests, docs, kepsSkipped } = part.value.response;
      return (
        <>
          {pullRequests.length === 0 ? (
            <Text size="sm" c="dimmed">
              この行を変更した PR は見つかりませんでした。
            </Text>
          ) : (
            <DetailList label="この行を変更した PR">
              {pullRequests.map((pr) => {
                const day = mergedDay(pr.mergedAt);
                return (
                  <li key={pr.number.toString()}>
                    {pr.url ? (
                      <Anchor href={pr.url} target="_blank" rel="noopener noreferrer" inherit>
                        {pullRequestName(pr)}
                      </Anchor>
                    ) : (
                      pullRequestName(pr)
                    )}
                    {day ? `（${day} マージ）` : null}
                    {pr.keps.map((k) => (
                      <span key={k.number.toString()}>
                        {" "}
                        <KepLink kep={k} />
                      </span>
                    ))}
                  </li>
                );
              })}
            </DetailList>
          )}
          {kepsSkipped ? (
            <Text size="sm" c="dimmed">
              PR に書かれた KEP は調べていません。PR の本文を GitHub から読むには、GitHub のトークンが要ります。
            </Text>
          ) : null}
          {docs.length > 0 ? (
            <DetailList label="公式ドキュメント">
              {docs.map((d) => (
                <li key={d.url} style={{ overflowWrap: "anywhere" }}>
                  <Anchor href={d.url} target="_blank" rel="noopener noreferrer" inherit>
                    {d.title || d.url}
                  </Anchor>
                </li>
              ))}
            </DetailList>
          ) : null}
        </>
      );
    }
  }
}

function KepLink({ kep }: { kep: KEP }) {
  const name = kepName(kep);
  return kep.url ? (
    <Anchor href={kep.url} target="_blank" rel="noopener noreferrer" inherit>
      {name}
    </Anchor>
  ) : (
    <>{name}</>
  );
}

/** 周辺情報の1つの一覧。label は一覧の名前（aria-label）。 */
function DetailList({ label, children }: { label: string; children: ReactNode }) {
  return (
    <Text component="ul" aria-label={label} size="sm" m={0} pl="lg">
      {children}
    </Text>
  );
}
