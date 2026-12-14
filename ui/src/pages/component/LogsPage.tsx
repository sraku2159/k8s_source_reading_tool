import { Alert, Paper, Stack, Text, Title } from "@mantine/core";
import { useEffect, useLayoutEffect, useReducer, useRef, type CSSProperties } from "react";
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
import { Loading } from "./Loading";

/** 一番下から、この幅（px）までにいれば、一番下を見ているとみなす。 */
const bottomSlackPx = 8;

/**
 * コンポーネントのログのページ。ビルドのログと実行のログを切り替えて読む（URL の kind=build がビルド、
 * デフォルトは実行）。開いているあいだは、新しいログが下に足されていく。
 */
export function LogsPage() {
  const { component = "" } = useParams();
  const [params] = useSearchParams();
  const kind = parseLogKind(params.get("kind"));
  return (
    <Stack component="section" gap="sm">
      <Title order={2} size="h3">
        ログ
      </Title>
      <nav aria-label="ログの種類" style={{ display: "flex", gap: 4 }}>
        <KindLink to="." current={kind === "run"}>
          実行のログ
        </KindLink>
        <KindLink to="?kind=build" current={kind === "build"}>
          ビルドのログ
        </KindLink>
      </nav>
      {/* 種類を切り替えたら、流れも表示も新しくする。 */}
      <LogView key={`${component}/${kind}`} component={component} kind={kind} />
    </Stack>
  );
}

/** ログの種類を切り替えるリンク。開いている種類は塗りつぶして示す。 */
function KindLink({ to, current, children }: { to: string; current: boolean; children: string }) {
  const style: CSSProperties = {
    padding: "2px 10px",
    borderRadius: "var(--mantine-radius-xl)",
    fontSize: "var(--mantine-font-size-sm)",
    textDecoration: "none",
    color: current ? "var(--mantine-primary-color-light-color)" : "var(--mantine-color-dimmed)",
    background: current ? "var(--mantine-primary-color-light)" : "transparent",
    fontWeight: current ? 600 : 400,
  };
  return (
    <Link to={to} aria-current={current ? "page" : undefined} style={style}>
      {children}
    </Link>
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
      {logs.error ? <Alert color="red">{describeLogError(component, logs.error)}</Alert> : null}
      {logs.dropped > 0 ? (
        <Text size="sm" c="dimmed" aria-label="省いた行">
          古い {logs.dropped} 行は省いています。新しい {maxLogLines} 行だけを表示しています。
        </Text>
      ) : null}
      {!logs.opened ? (
        logs.error ? null : (
          <Loading>ログを取得中</Loading>
        )
      ) : logs.lines.length === 0 ? (
        <Text size="sm">まだログがありません。</Text>
      ) : (
        <Paper withBorder radius="sm" ref={box} onScroll={onScroll} style={{ maxHeight: "70vh", overflow: "auto" }}>
          <Text
            component="ol"
            aria-label="ログの行"
            ff="monospace"
            size="xs"
            m={0}
            p="xs"
            style={{ listStyle: "none", whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}
          >
            {logs.lines.map((line, i) => (
              <li key={logs.dropped + i} style={{ display: "flex", gap: "1ch" }}>
                <time style={{ flex: "none", color: "var(--mantine-color-dimmed)" }}>{formatLogTime(line.time)}</time>
                <span>{line.text}</span>
              </li>
            ))}
          </Text>
        </Paper>
      )}
    </>
  );
}
