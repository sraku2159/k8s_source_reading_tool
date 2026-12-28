import { useDropped, useEvents } from "../api/ApiProvider";

/**
 * クラスタの操作の手順が終わるたび（成功と失敗のどちらでも）と、イベントが欠けたときに reload を呼ぶ。欠けたあいだに手順が
 * 終わったかもしれず、バックエンドが起動し直していれば、覚えていたものも変わっているため。
 */
export function useStepsEnded(reload: () => void): void {
  useEvents("cluster-progress", (p) => {
    if (p.status === "succeeded" || p.status === "failed") {
      reload();
    }
  });
  useDropped(reload);
}
