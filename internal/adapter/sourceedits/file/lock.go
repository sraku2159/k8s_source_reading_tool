package file

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/filelock"
)

// lock は、参照先のディレクトリ dir の .lock に flock の排他ロックを取り、外す関数を返す。.lock がなければ作る。
// 同じプロセスの別の goroutine や別の Store、別のプロセスのどれとも排他になる（filelock）。
func lock(dir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, lockFileName), os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("file source edits: open lock: %w", err)
	}
	unlock, err := filelock.Lock(f)
	if err != nil {
		return nil, fmt.Errorf("file source edits: lock: %w", err)
	}
	return unlock, nil
}
