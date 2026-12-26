package file

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// deletingPrefix は、消している途中のトレースのディレクトリの名前の頭。. で始まるので checkID を通らず、一覧に出ない。
const deletingPrefix = ".deleting-"

// Delete は port.TraceStore を満たす。書き込みのロックを取ってから、ディレクトリを隠しの名前に rename して一覧と
// Get から外し、そのあとで中身を消す。ロックを待っていた書き込みは、ロックを取ったあとでトレースがないことに気づき
// domain.ErrNotFound を返す（lockForWrite）。rename のあとで中身を消しきれなかったときも、トレースは消えたものとして
// nil を返す。残った隠しのディレクトリは、次に New したときに消す（removeLeftovers）。どのバージョンのトレースも消せる。
func (s *Store) Delete(ctx context.Context, id domain.TraceID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkID(id); err != nil {
		return err
	}
	unlock, err := lockFile(filepath.Join(s.dir(id), metaFile))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("file trace store: trace %q: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("file trace store: delete %q: lock: %w", id, err)
	}
	defer unlock()
	gone, err := s.hidden(id)
	if err != nil {
		return fmt.Errorf("file trace store: delete %q: %w", id, err)
	}
	if err := os.Rename(s.dir(id), gone); err != nil {
		return fmt.Errorf("file trace store: delete %q: %w", id, err)
	}
	if err := atomicfile.SyncDir(s.root); err != nil {
		return fmt.Errorf("file trace store: delete %q: %w", id, err)
	}
	_ = os.RemoveAll(gone) // 消しきれなければ removeLeftovers が消す。
	return nil
}

// hidden は、トレース id を消すときに rename する先のパスを返す。同じ名前が残っていても重ならないよう、乱数を付ける。
func (s *Store) hidden(id domain.TraceID) (string, error) {
	suffix, err := newID(s.now())
	if err != nil {
		return "", err
	}
	return filepath.Join(s.root, deletingPrefix+string(id)+"-"+string(suffix)), nil
}

// removeLeftovers は、Delete が消しきれなかった隠しのディレクトリを消す。消せなくてもトレースの読み書きには
// 響かないので、エラーは返さない（次の New でまた試す）。
func removeLeftovers(root string) {
	dirs, err := filepath.Glob(filepath.Join(root, deletingPrefix+"*"))
	if err != nil {
		return
	}
	for _, d := range dirs {
		_ = os.RemoveAll(d)
	}
}
