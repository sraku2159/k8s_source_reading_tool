// いまの状態を出す。読むだけで、何も変えない。
//   node mac-verify/state.mjs            数、置いてあるもの、コンポーネントの状態を JSON で出す
//   node mac-verify/state.mjs --running  5つのコンポーネントがすべて動き、進行中の操作がなければ 0 で終わる
//   node mac-verify/state.mjs --version  最後に起動した Kubernetes のバージョンだけを出す
import { firstRef, read } from "./api.mjs";

const names = ["etcd", "kube-apiserver", "kube-controller-manager", "kube-scheduler", "kube-proxy"];
const mode = process.argv[2] ?? "";

const status = await read("ClusterService/GetStatus");
const states = Object.fromEntries((status.components ?? []).map((c) => [c.component, c.state || `不明: ${c.stateError ?? ""}`]));
const { lastStarted = [] } = await read("ClusterService/ListSources");
const versions = Object.fromEntries(lastStarted.map((s) => [s.component, firstRef(s.source)]));

if (mode === "--running") {
  const ok = !status.operation && names.every((n) => states[n] === "running");
  console.log(JSON.stringify({ operation: status.operation ?? "", states }));
  process.exit(ok ? 0 : 1);
}
if (mode === "--version") {
  const v = versions["kube-apiserver"];
  if (!v) {
    console.error("最後に起動したバージョンが分かりません");
    process.exit(1);
  }
  console.log(v);
  process.exit(0);
}

const count = async (method, key) => {
  try {
    return ((await read(method))[key] ?? []).length;
  } catch (e) {
    return `読めない: ${e.message}`;
  }
};
const list = async (method, key) => {
  try {
    return (await read(method))[key] ?? [];
  } catch (e) {
    return `読めない: ${e.message}`;
  }
};
const goals = await list("GoalService/ListGoals", "goals");
const probes = await list("ProbeService/ListProbes", "probes");
console.log(
  JSON.stringify(
    {
      at: new Date().toISOString(),
      operation: status.operation ?? "",
      states,
      versions,
      traces: await count("TraceService/ListTraces", "traces"),
      goals: Array.isArray(goals) ? goals.map((g) => ({ id: g.id, title: g.title, traces: (g.traces ?? []).length })) : goals,
      captures: await count("CaptureService/ListCaptures", "captures"),
      snapshots: await count("SnapshotService/ListSnapshots", "snapshots"),
      breakpoints: await list("BreakpointService/ListBreakpoints", "breakpoints"),
      detailedFunctions: await list("DetailedFunctionService/ListDetailedFunctions", "functions"),
      probes: Array.isArray(probes) ? probes.length : probes,
    },
    null,
    2,
  ),
);
