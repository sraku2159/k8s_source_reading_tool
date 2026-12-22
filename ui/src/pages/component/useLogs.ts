import { useEffect, useReducer } from "react";
import { useApi } from "../../api/ApiProvider";
import { initialLogs, logsReducer, type LogKind, type LogsState } from "./logLines";
import { watchLogStream } from "./logStream";

/**
 * component の kind のログを読み、増える行を足しながら返す。component か kind が変わっても前の行は消さないので、
 * 使う側は key を変えて作り直す。
 */
export function useLogs(component: string, kind: LogKind): LogsState {
  const { cluster } = useApi();
  const [logs, dispatch] = useReducer(logsReducer, initialLogs);
  useEffect(() => {
    const controller = new AbortController();
    void (async () => {
      for await (const event of watchLogStream(cluster, component, kind, { signal: controller.signal })) {
        dispatch(event);
      }
    })();
    return () => controller.abort();
  }, [cluster, component, kind]);
  return logs;
}
