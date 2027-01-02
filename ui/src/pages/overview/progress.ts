import { seeOriginal } from "../../api/failure";
import { operationLabel } from "../../cluster/useRunningOperation";
import type { ClusterProgress } from "../../gen/ui/v1/ui_pb";

/** 手順の状態の表示名（ClusterProgress.status）。知らない値はそのまま出す。 */
const statusLabels: Record<string, string> = { started: "実行中", succeeded: "完了", failed: "失敗" };

/** 手順の表示名（usecase.Step）。知らない手順は値をそのまま返す（バックエンドが手順を足しても表示は崩さない）。 */
const stepLabels: Record<string, string> = {
  "create-boxes": "コンテナの用意",
  "destroy-boxes": "コンテナの片付け",
  "resolve-source": "ソースのダウンロードとコミットの確認",
  "read-dependency": "依存するバージョンの読み取り",
  "fetch-source": "ソースの取り出し",
  "go-version": "Go のバージョンの決定",
  build: "ビルド",
  "reuse-build": "前のビルドの利用",
  stop: "停止",
  "reset-data": "データの初期化",
  start: "起動",
  "remove-lease": "前のプロセスのロックの削除",
  "prepare-nodes": "Node の用意",
  "remember-start": "起動の内容の保存",
  record: "起動の記録",
};

/** 手順か、操作（対象のない進み具合。start はクラスタの起動）の表示名。 */
function progressName({ step, target }: Pick<ClusterProgress, "step" | "target">): string {
  return target === "" ? operationLabel(step) : (stepLabels[step] ?? step);
}

/** 手順の進み具合を1行で表す（例: ビルド（etcd）: 実行中）。 */
export function describeProgress(p: ClusterProgress): string {
  const target = p.target ? `（${p.target}）` : "";
  return `${progressName(p)}${target}: ${statusLabels[p.status] ?? p.status}`;
}

/** 直し方を書ける失敗の理由（ClusterProgress.error_kind。usecase.FailureKind の値ごと）。 */
const reasons: Record<string, string> = {
  "unfinished-stop":
    "停止が完了しないコンポーネントがあります。どれかと直し方は、上の「停止が完了しないコンポーネントがあります」に出ます",
  "source-unreachable":
    "ソースを取り出すリポジトリ（GitHub など）につながらないか、断られました。手元にあるバージョンなら、つながらなくても起動できます",
  "not-found":
    "指定した参照先（タグ、ブランチ、コミット）か、そのリポジトリが見つかりません。バージョンの書き方を確かめてください",
};

/** 失敗した手順 p を、使う人に向けた文にする。元のエラー（p.error）は別に出す（ErrorDetail）。 */
export function describeProgressFailure(p: Pick<ClusterProgress, "step" | "target" | "errorKind">): string {
  const of = p.target ? `${p.target} の` : "";
  // 参照先が見つからないと言えるのは、ソースを用意する手順だけ。操作全体の失敗には、その手順の種類がそのまま届く。
  const reason = reasons[p.errorKind];
  return `${of}${progressName(p)}に失敗しました。${reason ?? seeOriginal}。`;
}
