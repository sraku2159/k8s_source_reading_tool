import { Link } from "react-router";
import type { FeatureGate, GetLineInfoResponse, KEP } from "../../gen/ui/v1/ui_pb";
import { probeLineLink } from "../probes/probes";
import { describeGate, kepName, mergedDay, pullRequestName } from "./lineDetailLabels";
import { useLineDetails, type Part } from "./useLineDetails";

/**
 * ソースコードで選んだ行の周辺情報。その行で判定している feature gate（参照先でのデフォルト値、段階、KEP）と、
 * その行を変更した PR の履歴（PR に書かれた KEP つき）を出す。その行を観測する箇所に足すページへのリンクも出す。
 * 行ごとに key で作り直す。
 */
export function LineDetails({ component, path, line }: { component: string; path: string; line: number }) {
  const { info, gates } = useLineDetails(component, path, line);
  return (
    <section aria-label={`${line} 行目について`}>
      <h4 style={{ margin: "0.5em 0 0.25em" }}>{line} 行目について</h4>
      <p>
        <Link to={probeLineLink(component, path, line)}>この行を観測する箇所に足す</Link>
      </p>
      <GatesPart part={gates} />
      <InfoPart part={info} />
    </section>
  );
}

function GatesPart({ part }: { part: Part<FeatureGate[]> }) {
  switch (part.state) {
    case "loading":
      return <p>この行の feature gate を調べています。</p>;
    case "failed":
      return <p role="alert">{part.message}</p>;
    case "loaded":
      if (part.value.length === 0) {
        return null;
      }
      return (
        <ul aria-label="この行で判定している feature gate">
          {part.value.map((g) => (
            <li key={g.name}>
              <code>{g.name}</code>: {describeGate(g)}
              {g.kep ? (
                <>
                  {" "}
                  <KepLink kep={g.kep} />
                </>
              ) : null}
            </li>
          ))}
        </ul>
      );
  }
}

function InfoPart({ part }: { part: Part<GetLineInfoResponse> }) {
  switch (part.state) {
    case "loading":
      return <p>この行を変更した PR を調べています。</p>;
    case "failed":
      return <p role="alert">{part.message}</p>;
    case "loaded": {
      const { pullRequests, docs } = part.value;
      return (
        <>
          {pullRequests.length === 0 ? (
            <p>この行を変更した PR は見つかりませんでした。</p>
          ) : (
            <ul aria-label="この行を変更した PR">
              {pullRequests.map((pr) => {
                const day = mergedDay(pr.mergedAt);
                return (
                  <li key={pr.number.toString()}>
                    {pr.url ? (
                      <a href={pr.url} target="_blank" rel="noopener noreferrer">
                        {pullRequestName(pr)}
                      </a>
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
            </ul>
          )}
          {docs.length > 0 ? (
            <ul aria-label="公式ドキュメント">
              {docs.map((d) => (
                <li key={d.url}>
                  <a href={d.url} target="_blank" rel="noopener noreferrer">
                    {d.title || d.url}
                  </a>
                </li>
              ))}
            </ul>
          ) : null}
        </>
      );
    }
  }
}

function KepLink({ kep }: { kep: KEP }) {
  const name = kepName(kep);
  return kep.url ? (
    <a href={kep.url} target="_blank" rel="noopener noreferrer">
      {name}
    </a>
  ) : (
    <>{name}</>
  );
}
