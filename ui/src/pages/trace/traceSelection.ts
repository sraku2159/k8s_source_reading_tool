import type { TraceSummary } from "../../gen/ui/v1/ui_pb";
import { matchesQuery } from "../component/textQuery";
import { traceLabel } from "./traceList";

/** 一覧の絞り込み。kind は送信したオブジェクトの種類（空なら絞らない）、name は題名の一部（空なら絞らない）。 */
export interface TraceListFilter {
  kind: string;
  name: string;
}

const kindOf = (trace: TraceSummary): string => trace.object?.gvk?.kind ?? "";

/** filter に合うトレースだけを、元の順で返す。 */
export function filterTraces(traces: readonly TraceSummary[], filter: TraceListFilter): TraceSummary[] {
  return traces.filter(
    (t) => (filter.kind === "" || kindOf(t) === filter.kind) && matchesQuery(filter.name, [traceLabel(t)]),
  );
}

/** 絞り込みに選べる種類を、名前の順で返す。selected（URL で選んだ種類）は、その種類のトレースがなくても入れる。 */
export function traceKinds(traces: readonly TraceSummary[], selected: string): string[] {
  return [...new Set([...traces.map(kindOf), selected])].filter((k) => k !== "").toSorted();
}

/** 選んだトレースの集まりに id を足すか、あれば外した、新しい集まりを返す。 */
export function toggleSelection(selected: ReadonlySet<string>, id: string): ReadonlySet<string> {
  const next = new Set(selected);
  if (!next.delete(id)) {
    next.add(id);
  }
  return next;
}

/** traces（一覧に出しているもの）のうち、選んだものの ID を、一覧の順で返す。一覧から消えたものは入れない。 */
export function selectedIds(traces: readonly TraceSummary[], selected: ReadonlySet<string>): string[] {
  return traces.filter((t) => selected.has(t.id)).map((t) => t.id);
}
