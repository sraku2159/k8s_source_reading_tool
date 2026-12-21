package file

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// TestDeleteRemovesDirectory は、Delete がトレースのディレクトリを残さず、隠しのディレクトリも残さないことを確かめる。
func TestDeleteRemovesDirectory(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	s := newStore(t, root)
	id := record(t, s)
	must(t, s.Delete(ctx, id))
	entries, err := os.ReadDir(root)
	must(t, err)
	if len(entries) != 0 {
		t.Errorf("root after Delete has %v, want nothing", names(entries))
	}
}

// TestNewRemovesLeftovers は、Delete が消しきれなかった隠しのディレクトリを、次の New が消すことを確かめる。
// 作っている途中のディレクトリやトレースは消さない。
func TestNewRemovesLeftovers(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root)
	id := record(t, s)
	leftover := filepath.Join(root, deletingPrefix+"20261206T100000.000Z-000000000000-abc")
	must(t, os.MkdirAll(filepath.Join(leftover, "sub"), 0o700))
	creating := filepath.Join(root, ".creating-123")
	must(t, os.Mkdir(creating, 0o700))

	newStore(t, root)
	if _, err := os.Stat(leftover); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("leftover %s still exists (err %v)", leftover, err)
	}
	if _, err := os.Stat(creating); err != nil {
		t.Errorf("New removed %s: %v", creating, err)
	}
	if _, err := s.Get(t.Context(), id); err != nil {
		t.Errorf("Get(%s) after New = %v", id, err)
	}
}

// TestDeleteWhileWriting は、書き足している途中に Delete しても、書き足しは成功するか domain.ErrNotFound を返し、
// 消したあとにディレクトリが戻らないことを確かめる。
func TestDeleteWhileWriting(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	s := newStore(t, root)
	header, steps, values, _ := sampleTrace()
	id, err := s.Create(ctx, header)
	must(t, err)
	other := newStore(t, root)

	var wg sync.WaitGroup
	errs := make(chan error, 200)
	for w := range 4 {
		wg.Go(func() {
			for i := range 50 {
				step := steps[0]
				step.ID = domain.StepID(string(step.ID) + "-" + string(rune('a'+w)) + "-" + string(rune('A'+i%26)))
				errs <- other.AppendStep(ctx, id, step, values[0])
			}
		})
	}
	must(t, s.Delete(ctx, id))
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("AppendStep during Delete = %v, want nil or ErrNotFound", err)
		}
	}
	if _, err := os.Stat(s.dir(id)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("trace directory after Delete: %v, want not exist", err)
	}
}

func names(entries []os.DirEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Name()
	}
	return out
}
