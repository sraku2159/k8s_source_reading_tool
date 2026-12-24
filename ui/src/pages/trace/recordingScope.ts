import { operationLabel, traceLabel } from "./traceList";
import type { RecordingStatus } from "./useRecording";

/** 送信したオブジェクトが分からない記録で、記録が終わったあとの分け方（docs/decisions/0016-trace-filtering.md）。 */
const byFirstCreated =
  "記録の中で最初に作られたオブジェクトに関係しない処理を隠します。kube-apiserver が自分で作ったもの（Service の IPAddress など）は数えません。作られたオブジェクトがなければ、すべての処理を出します。";

/** 隠した処理の出し方（トレースのページの「関係しない処理も出す」）。 */
const howToShow = "隠した処理は、トレースのページで出せます。";

/**
 * 記録が終わったあと、トレースにどの処理を出すかの説明。記録の途中なら、その記録の始め方（送信、送信を待たずに始めた、
 * 起動の操作）に合わせる。記録していないか、状態が分からないときは、「記録を始める」で始めるとどうなるかを書く。
 */
export function describeRecordingScope(status: RecordingStatus): string {
  if (status.state !== "recording") {
    return `「記録を始める」で始めた記録が終わると、${byFirstCreated}${howToShow}`;
  }
  if (status.startup.length > 0) {
    return `この記録は、${traceLabel(status)}です。関係する処理への絞り込みはせず、すべての処理を出します。`;
  }
  if (status.object?.name) {
    const op = operationLabel(status.object.operation);
    return `この記録は、${traceLabel(status)} の送信${op ? `（${op}）` : ""}で始めたものです。記録が終わると、送信したデータに関係しない処理を隠します。${howToShow}`;
  }
  return `この記録は、送信を待たずに始めたものです。記録が終わると、${byFirstCreated}${howToShow}`;
}
