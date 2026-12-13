// シナリオの設定。どれも環境変数で変えられる。デフォルトは experiments/mac-up の手順で用意した Mac の値。

/** UI と API の URL（kaidoku-dev up の最後の行に出る）。 */
export const baseURL = process.env.KAIDOKU_URL ?? "http://127.0.0.1:8080";

/** kubectl を動かすときのコンテナのネットワーク（kube-apiserver は Mac に出していないため）。 */
export const kubeNetwork = process.env.KAIDOKU_KUBE_NETWORK ?? "kaidoku-kaidoku";

/** admin の kubeconfig をコピーしてくるコンテナ。 */
export const kubeSourceBox = process.env.KAIDOKU_KUBE_BOX ?? "kaidoku-backend";

/** kubectl のイメージ。 */
export const kubectlImage = process.env.KAIDOKU_KUBECTL_IMAGE ?? "registry.k8s.io/kubectl:v1.36.0";

/** クラスタを構成するコンポーネント（フェーズ1）。 */
export const components = ["etcd", "kube-apiserver", "kube-controller-manager", "kube-scheduler"] as const;

/** クラスタが起動するまで待つ時間。初回はソースの取得と4つのビルドで20分ほどかかる。 */
export const startTimeoutMs = Number(process.env.KAIDOKU_START_TIMEOUT_MS ?? 45 * 60_000);
