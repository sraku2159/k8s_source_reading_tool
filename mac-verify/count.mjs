// 溜まったトレースを数える。何も消さない（PR #1072 の画面の確認と同じ API を呼ぶだけ）。
import { read as call } from "./api.mjs";

const since = Date.parse(process.env.SINCE ?? "2027-01-02T22:28:00+09:00");
const jst = (t) => new Date(t).toLocaleString("ja-JP", { timeZone: "Asia/Tokyo" });
const name = (t) => `${t.object?.kind ?? "起動の記録"} ${t.object?.namespace ?? ""}/${t.object?.name ?? ""}`;
const { traces = [], unreadable = [] } = await call("TraceService/ListTraces");
const recent = traces.filter((t) => Date.parse(t.startedAt) >= since);
const old = traces.filter((t) => Date.parse(t.startedAt) < since);
const p = old.length ? await call("TraceService/PreviewTraceDeletion", { ids: old.map((t) => t.id) }) : {};
const ids = new Set(p.deletable);
const del = old.filter((t) => ids.has(t.id));
const kept = (p.kept ?? []).map((k) => k.reason.replace("TRACE_KEEP_REASON_", ""));
console.log(`全部: ${traces.length} 件（読めないもの ${unreadable.length} 件）`);
console.log(`${jst(since)} 以降（画面で選択を外す）: ${recent.length} 件`);
for (const t of recent) console.log(`  ${jst(t.startedAt)} ${name(t)}`);
console.log(`それより前（画面で選んだままにする）: ${old.length} 件`);
console.log(`  消すもの: ${del.length} 件${del.length ? `、一番古い ${jst(del.at(-1).startedAt)}、一番新しい ${jst(del[0].startedAt)}` : ""}`);
console.log(`  残すもの: ${kept.length} 件 ${[...new Set(kept)].map((r) => `${r} ${kept.filter((k) => k === r).length}`).join("、")}`);
console.log(`  一緒に消えるスナップショット: ${p.captures ?? 0} 個、空くディスク ${((Number(p.captureDiskUsage ?? 0)) / 2 ** 30).toFixed(2)} GiB${p.capturesError ? `（調べられなかった: ${p.capturesError}）` : ""}`);
console.log(`  自動で消える期限が早まるトレース: ${(p.sooner ?? []).length} 件（消す前に期限を過ぎるもの ${(p.sooner ?? []).filter((e) => Date.parse(e.expiresAt) <= Date.now()).length} 件）`);
console.log(`消したあとに残る件数: ${traces.length - del.length} 件`);
