// 確認で使う API の呼び出し。読むだけで、何も変えない。
export const base = process.env.KD_URL ?? "http://127.0.0.1:8080";

export async function read(method, body = {}) {
  const res = await fetch(`${base}/api/kaidoku.ui.v1.${method}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`${method}: ${res.status} ${await res.text()}`);
  return res.json();
}

/** value の中で最初に見つかった ref。 */
export function firstRef(value) {
  if (value === null || typeof value !== "object") return undefined;
  if (typeof value.ref === "string" && value.ref !== "") return value.ref;
  for (const v of Object.values(value)) {
    const found = firstRef(v);
    if (found !== undefined) return found;
  }
  return undefined;
}
