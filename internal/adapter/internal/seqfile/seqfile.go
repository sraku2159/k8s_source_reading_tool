// Package seqfile は、最後に使った番号を1つだけ書いたファイル（10進数と改行）を読み書きする。番号を進めるあいだの排他と、
// エラーの文は呼ぶ側が決める。アダプターの中だけで使う（internal）。
package seqfile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
)

// Read は path の番号を返す。ファイルがなければ 0。
func Read(path string) (int64, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	seq, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", path, err)
	}
	return seq, nil
}

// Write は path の番号を seq に置き換える。途中で失敗したら、前の番号のまま。
func Write(path string, seq int64) error {
	return atomicfile.Write(path, []byte(strconv.FormatInt(seq, 10)+"\n"))
}
