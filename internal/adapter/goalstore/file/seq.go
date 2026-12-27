package file

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// nextSeq は、これまでに使った番号のどれよりも大きい番号を .seq に書いて返す。ロックを持って呼ぶ。
//
// 使った番号は、.seq の番号、残っているゴールの ID の番号（読めないゴールも）、ゴールを最後に残したときの番号のうち、
// 一番大きいもの。.seq をなくしたり、バックアップから古いものに戻したりしても、前からあるゴールの ID を使わないようにするため。
// .seq が要るのは、消したゴールの番号も使い回さないため。
func (s *Store) nextSeq() (int64, error) {
	path := filepath.Join(s.root, seqFileName)
	last, err := readSeq(path)
	if err != nil {
		return 0, fmt.Errorf("file goal store: %w", err)
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return 0, fmt.Errorf("file goal store: %w", err)
	}
	for _, e := range entries {
		last = max(last, s.usedSeq(domain.GoalID(e.Name())))
	}
	if err := atomicfile.Write(path, []byte(strconv.FormatInt(last+1, 10)+"\n")); err != nil {
		return 0, fmt.Errorf("file goal store: write %s: %w", path, err)
	}
	return last + 1, nil
}

// readSeq は、path の番号を返す。ファイルがないか、中身が番号でなければ（空か壊れている）0 を返す。
func readSeq(path string) (int64, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	seq, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0, nil
	}
	return seq, nil
}

// usedSeq は、ゴール id が使っている番号（ID の番号と、最後に残したときの番号の大きいほう）を返す。id がゴールの ID の形で
// なければ 0。ゴールを読めなければ、ID の番号だけを使う。
func (s *Store) usedSeq(id domain.GoalID) int64 {
	if !validID(id) {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(string(id), idPrefix), 10, 64)
	if err != nil {
		return 0 // int64 に入らない番号は、このツールでは作らない。
	}
	if g, err := s.read(id); err == nil {
		return max(n, g.GetSeq())
	}
	return n
}
