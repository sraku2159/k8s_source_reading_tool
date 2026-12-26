package file

import (
	"os"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/filelock"
)

// lockFile は path に flock の排他ロックを取り、外す関数を返す。path がなければ、作らずにエラーを返す。
// 同じプロセスの別の goroutine や別の Store、別のプロセスのどれとも排他になる（filelock）。
func lockFile(path string) (func(), error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return filelock.Lock(f)
}
