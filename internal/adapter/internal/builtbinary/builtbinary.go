// Package builtbinary は、参照先からビルドしたコンポーネントのバイナリが、もうできているかを確かめる。アダプターの中だけで
// 使う（internal）。
package builtbinary

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Check は、component のバイナリ path があるかを確かめる。まだなければ、domain.ErrNotReady を包み、原因の種類
// （domain.UnknownNotBuilt）を付けたエラーを返す。
func Check(component domain.ComponentName, path string) error {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &domain.UnknownError{
			Cause: domain.UnknownNotBuilt,
			Err:   fmt.Errorf("%s is not built yet (%s): %w", component, path, domain.ErrNotReady),
		}
	}
	return err
}
