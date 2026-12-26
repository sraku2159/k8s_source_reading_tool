/** 配置に使う、コンポーネントの名前と依存（ListComponents の Component のうち配置に要るもの）。 */
export interface Dependent {
  name: string;
  dependsOn: readonly string[];
}

/** 全体図の中のコンポーネントの置き場所。列は依存をたどる回数、行は同じ列の中での定義の順。 */
export interface Cell {
  name: string;
  column: number;
  row: number;
}

/**
 * コンポーネントの置き場所を、依存の順から決める。依存のないコンポーネントを左端の列に置き、
 * ほかは依存先のうち最も右にあるものの1つ右の列に置く。同じ列の中は定義の順に上から並べる。
 * 知らない名前への依存は無視し、依存が輪になっていたら輪を閉じる依存を無視する（定義の順に辿るので、
 * 同じ入力からは同じ配置になる）。同じ名前が2度出たら最初のものだけを使う。
 */
export function layoutComponents(components: readonly Dependent[]): Cell[] {
  const byName = new Map<string, Dependent>();
  for (const c of components) {
    if (!byName.has(c.name)) {
      byName.set(c.name, c);
    }
  }
  const depths = new Map<string, number>();
  const rows = new Map<number, number>();
  return [...byName.keys()].map((name) => {
    const column = depthOf(name, byName, depths, new Set());
    const row = rows.get(column) ?? 0;
    rows.set(column, row + 1);
    return { name, column, row };
  });
}

/** name の依存をたどる回数（いちばん長いもの）。depths に覚えて同じ計算をくり返さない。visiting は辿っている途中の名前。 */
function depthOf(
  name: string,
  byName: ReadonlyMap<string, Dependent>,
  depths: Map<string, number>,
  visiting: ReadonlySet<string>,
): number {
  const known = depths.get(name);
  if (known !== undefined) {
    return known;
  }
  const path = new Set(visiting).add(name);
  let depth = 0;
  for (const dep of byName.get(name)?.dependsOn ?? []) {
    if (byName.has(dep) && !path.has(dep)) {
      depth = Math.max(depth, depthOf(dep, byName, depths, path) + 1);
    }
  }
  depths.set(name, depth);
  return depth;
}
