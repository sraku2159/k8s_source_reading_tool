import { kubernetesRef } from "./env";

/** 確かめるクラスタのバージョン（KAIDOKU_KUBERNETES_REF）に合わせて、シナリオが開く行の番号を選ぶ。v1.38.0 のほかは v1.36.0 の行。 */
export const lineAt = (v136: number, v138: number): number => (kubernetesRef === "v1.38.0" ? v138 : v136);
