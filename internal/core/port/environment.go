package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Environment は実行環境（拡張点: 実行環境の追加）。
// バックエンドは実行環境の Linux マシンの中で動き、Mac には UI のポートだけを出す
// （docs/decisions/0001-tech-stack.md の「決めたこと」）。Environment を使うのは Mac の側の用意
// （usecase.Provisioner）だけで、どの実行環境でも同じ domain.ProvisionDefinition の各ツールの InstallCommand と
// バックエンドの起動のコマンドを Exec で実行する。ソースコードの取得は、マシンの中のバックエンドが
// SourceRepository で行う（docs/decisions/0002-provisioning-and-cluster.md）。
type Environment interface {
	// Create はマシンを作って起動する。すでに同じ仕様で動いていれば何もしない。
	Create(ctx context.Context, spec domain.MachineSpec) error
	// Destroy はマシンを削除する。存在しなければ何もしない。
	Destroy(ctx context.Context) error
	// Status はマシンの状態を返す。
	Status(ctx context.Context) (domain.EnvironmentState, error)
	// Exec はマシンの中でコマンドを実行し、終わるまで待って終了コードを返す。
	// コマンドを起動できなかったときは error を返す。マシンがなければ domain.ErrNotReady を返す。
	Exec(ctx context.Context, cmd domain.Command) (exitCode int, err error)
	// Address は、マシンの中で待ち受けるポートを Mac のブラウザから開くアドレス（host:port）を返す。
	// ホストはループバック（localhost、127.0.0.1、::1）にする。
	Address(ctx context.Context, port int) (string, error)
}
