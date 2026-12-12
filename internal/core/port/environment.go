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
	// あれば作り直さず、止まっていれば起動する。同じ名前の箱が別の定義で残っていれば domain.ErrAlreadyExists を
	// 返す。作れない箱の種類や定義には domain.ErrInvalidArgument を返す。
	// 返す Endpoints.Agents は set の箱をすべて含み、Endpoints.UI は set.UIPort が 0 でなければループバックの
	// アドレスにする。
	Create(ctx context.Context, set domain.BoxSet) (domain.Endpoints, error)
	// Destroy は set の箱と共有の置き場（保存したデータを含む）と内側のネットワークを削除する。ないものは飛ばす。
	Destroy(ctx context.Context, set domain.BoxSet) error
	// Status は set の箱ごとの状態を、箱の名前で引けるように返す。
	Status(ctx context.Context, set domain.BoxSet) (map[string]domain.BoxState, error)
}
