import { useEffect, useLayoutEffect, useReducer, useRef } from "react";
import { Link, useParams, useSearchParams } from "react-router";
import { useApi } from "../../api/ApiProvider";
import {
  describeLogError,
  formatLogTime,
  initialLogs,
  logsReducer,
  maxLogLines,
  parseLogKind,
  type LogKind,
} from "./logLines";
import { watchLogStream } from "./logStream";

/** 一番下から、この幅（px）までにいれば、一番下を見ているとみなす。 */
const bottomSlackPx = 8;

/**
 * コンポーネントのログのページ。ビルドのログと実行のログを切り替えて読む（URL の kind=build がビルド、
 * 既定は実行）。開いているあいだは、新しいログが下に足されていく。
 */
export function LogsPage() {
  const { component = "" } = useParams();
  const [params] = useSearchParams();
  const kind = parseLogKind(params.get("kind"));
  return (
    <section>
      <h2>ログ</h2>
      <nav aria-label="ログの種類">
        <Link to="." aria-current={kind === "run" ? "page" : undefined}>
          実行のログ
        </Link>{" "}
        <Link to="?kind=build" aria-current={kind === "build" ? "page" : undefined}>
          ビルドのログ
        </Link>
      </nav>
      {/* 種類を切り替えたら、流れも表示も新しくする。 */}
      <LogView key={`${component}/${kind}`} component={component} kind={kind} />
    </section>
  );
}

function LogView({ component, kind }: { component: string; kind: LogKind }) {
  const { cluster } = useApi();
  const [logs, dispatch] = useReducer(logsReducer, initialLogs);
  const box = useRef<HTMLDivElement>(null);
  const atBottom = useRef(true);

  useEffect(() => {
    const controller = new AbortController();
    void (async () => {
      for await (const event of watchLogStream(cluster, component, kind, { signal: controller.signal })) {
        dispatch(event);
      }
    })();
    return () => controller.abort();
  }, [cluster, component, kind]);

  // 一番下を見ているあいだだけ、新しい行に合わせて下まで送る（上に戻って読んでいるときは動かさない）。
  useLayoutEffect(() => {
    const el = box.current;
    if (el && atBottom.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, [logs.lines]);
  const onScroll = () => {
    const el = box.current;
    if (el) {
      atBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight <= bottomSlackPx;
    }
  };

  return (
    <>
      {logs.error ? <p role="alert">{describeLogError(component, logs.error)}</p> : null}
      {logs.dropped > 0 ? (
        <p aria-label="省いた行">
          古い {logs.dropped} 行は省いています。新しい {maxLogLines} 行だけを表示しています。
        </p>
      ) : null}
      {!logs.opened ? (
        logs.error ? null : (
          <p>ログを取得中</p>
        )
      ) : logs.lines.length === 0 ? (
        <p>まだログがありません。</p>
      ) : (
        <div ref={box} onScroll={onScroll} style={{ maxHeight: "70vh", overflow: "auto" }}>
          <ol
            aria-label="ログの行"
            style={{ listStyle: "none", margin: 0, padding: 0, fontFamily: "monospace", whiteSpace: "pre-wrap" }}
          >
            {logs.lines.map((line, i) => (
              <li key={logs.dropped + i} style={{ display: "flex", gap: "1ch" }}>
                <time style={{ flex: "none", color: "#64748b" }}>{formatLogTime(line.time)}</time>
                <span>{line.text}</span>
              </li>
            ))}
          </ol>
        </div>
      )}
    </>
  );
}
