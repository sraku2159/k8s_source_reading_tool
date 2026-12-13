package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Environment は箱の提供者（拡張点: 実行環境の追加）。構成の定義の配置のうち、自分が作る箱の組
// （domain.BoxSet）を作り、各箱のエージェントへのつなぎ先を返す（docs/decisions/0006-runtime-topology.md の
// 「決めたこと」の1、3、6）。例: コンテナのランタイム、OrbStack の Linux マシン、KubeVirt、クラウドの VM。
// 1つの構成で複数の提供者を使えるように、提供者は渡された組の箱だけを扱い、ほかの箱を知らない。
//
// Environment を使うのは Mac の側の起動のコマンド（usecase.Provisioner）だけで、バックエンドは箱を作らない。
// 箱を作るときに、各箱にエージェントを起動する（コンテナでは PID 1、マシンではプロセス）。ソースコードの取得、
// ビルド、コンポーネントの起動と追跡は、バックエンドがエージェント越しに行い、提供者の API（docker.sock など）は
// 使わない。docker compose などの特定のツールを使うかは、実装の中の選択にする。
//
// 権限（domain.Permission）は、実装がその箱の種類の Linux の権限（capability、seccomp、tracefs のマウントなど）に
// 読み替える。外に出すポートは UI（set.UIPort）だけで、Mac の localhost だけに出す。
type Environment interface {
	// Create は set の箱、共有の置き場、内側のネットワークを作って起動し、つなぎ先を返す。すでに同じ定義で
	// あれば作り直さず、止まっていれば起動する。set.Credentials は同じ定義かどうかの比べに含めない。各箱には、
	// set.Credentials のその箱の証明書と鍵を、その箱のエージェントだけが読めるファイルとして置き、前の起動の
	// ものは置き換える（エージェントが起動のときに読むなら、置き換えたあとでエージェントを起動し直す）。
	// イメージと共有の置き場には置かない。同じ名前の箱が別の定義で残っているか、箱のイメージが作ったあとで
	// 新しくなっていれば、その箱だけを作り直す（置き場は残すので、置き場の中のデータは続けて使える）。箱を作り
	// 直せない提供者（中のデータが箱と一緒に消える VM など）は、作り直さずに domain.ErrAlreadyExists を返す。
	// 同じ名前のものがこの組の箱でなければ、何も変えずに domain.ErrAlreadyExists を返す。
	// 作れない箱の種類や定義には domain.ErrInvalidArgument を返す。
	// 返す Endpoints.Agents は set の箱をすべて含み、Endpoints.UI は set.UIPort が 0 でなければループバックの
	// アドレスにする。
	Create(ctx context.Context, set domain.BoxSet) (domain.Endpoints, error)
	// Destroy は set の箱と内側のネットワークを削除する。scope が domain.DestroyWithData なら、置き場（保存した
	// データを含む）も削除する。domain.DestroyBoxes なら置き場を残す。ないものは飛ばす。置き場を持たない提供者は
	// scope によらず箱ごと消す（箱の中のデータも消える）。
	Destroy(ctx context.Context, set domain.BoxSet, scope domain.DestroyScope) error
	// Status は set の箱ごとの状態を、箱の名前で引けるように返す。
	Status(ctx context.Context, set domain.BoxSet) (map[string]domain.BoxState, error)
}

// AgentCredentialIssuer は、構成ごとの認証局を作り、各箱のエージェントの証明書と、バックエンドのクライアントの
// 証明書を発行する（docs/decisions/0010-agent-api.md の「決めたこと」の2）。使うのは Mac の側の起動のコマンド
// （usecase.Provisioner）だけ。認証局の秘密鍵は返さない。実装は、作ったものを Mac の側に置いておき、期限まで
// 余裕があるうちは使い回してよい（同じ構成の2回目の起動で箱の証明書を変えず、箱を起動し直さないため。Issue #443）。
type AgentCredentialIssuer interface {
	// Issue は、def の配置の箱ごとに証明書と鍵を返す（箱の名前で引ける）。どの箱にも同じ認証局の証明書を入れ、
	// サーバーの証明書の SAN は箱の名前にする。バックエンドを置いた箱だけに、バックエンドのクライアントの証明書
	// （名前は domain.BackendClientName）を入れる。
	// def が domain.RuntimeDefinition.Validate を通らなければ domain.ErrInvalidArgument を返す。
	Issue(ctx context.Context, def domain.RuntimeDefinition) (map[string]domain.AgentCredentials, error)
}

// KubernetesCredentialSource は、構成で1つの Kubernetes の認証局と、複数のコンポーネントが共有する鍵のファイルを
// 返す（docs/decisions/0014-cluster-ca-across-boxes.md）。使うのは Mac の側の起動のコマンド（usecase.Provisioner）
// だけ。まだ新しいものがあれば使い回し、箱を作り直してもクラスタの証明書の信頼が続くようにする。
type KubernetesCredentialSource interface {
	// Files は、ファイルの名前（ディレクトリを含まない）から中身へを返す（domain.AgentCredentials.Kubernetes）。
	// def が domain.RuntimeDefinition.Validate を通らなければ domain.ErrInvalidArgument を返す。
	Files(ctx context.Context, def domain.RuntimeDefinition) (map[string][]byte, error)
}
