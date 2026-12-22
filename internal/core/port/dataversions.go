package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// DataVersions は、コンポーネントが保存したデータに、どのバージョンが書いたかを残し、返す。
// 記録はデータと一緒に置き、DataResetter.ResetData でデータと一緒に消える。バックエンドやエージェントを起動し直しても残る。
//
// データを持たないコンポーネントでは、RecordDataWriter は何もせず、DataHistory はゼロ値を返す。
// どちらも、知らない名前には domain.ErrNotFound を返す。
type DataVersions interface {
	// RecordDataWriter は、これから w がコンポーネント name のデータに書くことを残す。書くプロセスを起動する前に呼ぶ
	// （起動してから残すと、起動に失敗したり途中で落ちたりしたときに、書いたバージョンが残らない）。name が動いていても
	// 呼べる（etcd が動いているところに kube-apiserver を起動するとき）。記録は domain.DataHistory.WithWriter で足す。
	RecordDataWriter(ctx context.Context, name domain.ComponentName, w domain.DataWriter) error
	// DataHistory は、コンポーネント name のデータと、それに書いたバージョンを返す。データがなければ、残した記録があっても
	// ゼロ値を返す。バージョンを残さずに書かれたデータと、記録が読めないデータでは、Incomplete を true にする。
	DataHistory(ctx context.Context, name domain.ComponentName) (domain.DataHistory, error)
}
