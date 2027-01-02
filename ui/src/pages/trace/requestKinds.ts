/**
 * kube-apiserver が書き込みの要求を受け取ってから、etcd に書く前までのステップの種類（Step.kind）。受け取り、デコード、patch の適用、
 * admission、検証。組み込みの観測する箇所（probecatalog/builtin の probes.yaml）の stepKind と同じ名前にする。
 */
export const requestKinds: ReadonlySet<string> = new Set([
  "apiserver-request",
  "apiserver-decode",
  "apiserver-patch",
  "apiserver-admit",
  "apiserver-validate",
  "apiserver-admission-validate",
]);
