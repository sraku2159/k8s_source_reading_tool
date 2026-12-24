// シナリオの設定。どれも環境変数で変えられる。デフォルトは experiments/mac-up の手順で用意した Mac の値。

/** UI と API の URL（kaidoku-dev up の最後の行に出る）。 */
export const baseURL = process.env.KAIDOKU_URL ?? "http://127.0.0.1:8080";

/** kubectl を動かすときのコンテナのネットワーク（kube-apiserver は Mac に出していないため）。 */
export const kubeNetwork = process.env.KAIDOKU_KUBE_NETWORK ?? "kaidoku-kaidoku";

/** admin の kubeconfig をコピーしてくるコンテナ。 */
export const kubeSourceBox = process.env.KAIDOKU_KUBE_BOX ?? "kaidoku-backend";

/** kubectl のイメージ。 */
export const kubectlImage = process.env.KAIDOKU_KUBECTL_IMAGE ?? "registry.k8s.io/kubectl:v1.36.0";

/**
 * クラスタが動いていないときに起動する Kubernetes のバージョン。06〜08 のシナリオがこのバージョンのソースの行を開くので、
 * デフォルト（最新の正式リリース）に任せずに指定する。
 */
export const kubernetesRef = process.env.KAIDOKU_KUBERNETES_REF ?? "v1.36.0";

/** Deployment を作ったときに処理が通るコンポーネント。kube-proxy は Service がないと何もしないので入らない。 */
export const deploymentPathComponents = [
  "etcd",
  "kube-apiserver",
  "kube-controller-manager",
  "kube-scheduler",
] as const;

/** クラスタを構成するコンポーネント（全体図と状態の一覧に出るもの）。kube-proxy は Node のコンテナで動く（#574）。 */
export const components = [...deploymentPathComponents, "kube-proxy"] as const;

/** クラスタが起動するまで待つ時間。初回はソースの取得と5つのビルドで20分ほどかかる。 */
export const startTimeoutMs = Number(process.env.KAIDOKU_START_TIMEOUT_MS ?? 45 * 60_000);

/** シナリオが作るものの名前の頭。 */
export const namePrefix = process.env.KAIDOKU_NAME_PREFIX ?? "check9-";

/** etcd のデータを消すシナリオ（erase/）を動かすか。デフォルトでは動かさない。 */
export const eraseData = process.env.KAIDOKU_ERASE_DATA === "1";
