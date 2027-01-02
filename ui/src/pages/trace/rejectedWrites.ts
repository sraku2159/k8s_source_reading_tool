import { requestKinds } from "./requestKinds";

/** rejectedWrites が読む、ステップの項目。goroutine は、同じ goroutine かを見分けるだけに使う。0 か、ないときは読めなかったもの。 */
interface Step {
  id: string;
  component?: string;
  kind?: string;
  goroutine?: bigint | string;
  extracted?: Record<string, string>;
}

/** rejectedWrites が読む、関連付けの項目（両端のステップの ID）。 */
interface Link {
  from: string;
  to: string;
}

/**
 * 断られた書き込みと更新のステップの ID。断られるかどうかは、ほかの書き込みと重なったかで決まり、やり直した分は成功した書き込みとして
 * 数に入るので、比べない。断るのは次の2つ。
 *
 * - etcd: kube-apiserver は、キーの ModRevision を比べて書く。読んだあとにほかの書き込みが先に入ると etcd は書かずに断り
 *   （succeeded が false）、kube-apiserver は読み直してもう一度書く（apiserver v1.36.0 etcd3/store.go の GuaranteedUpdate）。
 *   断った結果は Txn の戻りにあるので、関連付けでつながる受信（etcd-receive）も同じ書き込みとして除く。
 * - kube-apiserver: controller が送った更新の resourceVersion が古いと、mutating admission のあと、検証に進まずに 409 を返し
 *   （registry/generic/registry/store.go の Update）、controller が読み直して送り直す。
 *
 * kube-apiserver の etcd への書き込みを観測できない Kubernetes v1.31 以前では、断られた書き込みのステップがない。kube-apiserver が
 * 同じ goroutine で前の処理からやり直したら、つながる先のないまま終わった前の回を、断られたものとみなす。
 *
 * 断られた書き込みにだけつながる、kube-apiserver の前の処理（requestKinds）も除く。受け取りとデコードは、kube-apiserver の中で
 * やり直した書き込みにもつながるときは残す。
 *
 * admission plugin が検証の前に断った更新も、記録では同じ形になるので除かれる。
 *
 * links は、記録の途中なら undefined。関連付けがまだ決まっていないので、断られたことがステップの値で分かる書き込みだけを返す。
 */
export function rejectedWrites(steps: readonly Step[], links: readonly Link[] | undefined): ReadonlySet<string> {
  if (links === undefined) {
    return new Set(steps.filter(wasRejected).map((s) => s.id));
  }
  const next = nextSteps(links);
  const isRequest = (s: Step) => requestKinds.has(s.kind ?? "");
  const receives = new Set(steps.filter((s) => s.kind === "etcd-receive").map((s) => s.id));
  const goroutineOf = (s: Step) => `${s.component} ${s.goroutine}`;
  const lastRequests = new Map(steps.filter((s) => isRequest(s)).map((s) => [goroutineOf(s), s.id]));
  const isRetried = (s: Step) => Number(s.goroutine ?? 0) !== 0 && lastRequests.get(goroutineOf(s)) !== s.id;
  const isStaleUpdate = (s: Step) => s.kind === "apiserver-admit" && s.extracted?.operation === "UPDATE";
  const isRefused = (s: Step) => isRequest(s) && !next.has(s.id) && (isRetried(s) || isStaleUpdate(s));

  const rejected = new Set(steps.filter((s) => wasRejected(s) || isRefused(s)).map((s) => s.id));
  const received = links.filter((l) => rejected.has(l.to) && receives.has(l.from)).map((l) => l.from);
  const requests = steps.filter((s) => isRequest(s)).map((s) => s.id);
  return new Set([...withStepsLeadingOnlyTo(rejected, requests, next), ...received]);
}

/** etcd が断ったことが、取り出した値で分かるステップか。 */
const wasRejected = (s: Step) => s.extracted?.succeeded === "false";

/** ステップの ID ごとの、関連付けでつながる先のステップの ID。つながる先のないステップは入れない。 */
function nextSteps(links: readonly Link[]): ReadonlyMap<string, readonly string[]> {
  const next = new Map<string, string[]>();
  for (const l of links) {
    next.set(l.from, [...(next.get(l.from) ?? []), l.to]);
  }
  return next;
}

/** ids に、candidates のうち、つながる先がすべて ids のもの（それにだけつながるものも）を足す。 */
function withStepsLeadingOnlyTo(
  ids: ReadonlySet<string>,
  candidates: readonly string[],
  next: ReadonlyMap<string, readonly string[]>,
): ReadonlySet<string> {
  const added = candidates.filter((id) => !ids.has(id) && next.get(id)?.every((to) => ids.has(to)));
  return added.length === 0 ? ids : withStepsLeadingOnlyTo(new Set([...ids, ...added]), candidates, next);
}
