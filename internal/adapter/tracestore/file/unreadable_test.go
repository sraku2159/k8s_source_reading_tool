package file

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 1つのファイルが壊れても、ほかのトレースは一覧に出て読め、壊れたトレースは、どれがなぜ読めないかを返す。壊れたファイルは変えない。
// ステップの行だけが壊れた、完了したトレースは一覧に出し、開くときに何行目が読めないかを返す（その行を飛ばして見せない）。
func TestOneBrokenFileHidesOnlyItsTrace(t *testing.T) {
	garbage := []byte("\x00\x00\x00\x00")
	line := append(slices.Clone(garbage), '\n')
	for _, tt := range []struct {
		name   string
		file   string
		data   []byte
		listed bool
		reason string
	}{
		{name: "empty header", file: metaFile, reason: "meta.json"},
		{name: "broken header", file: metaFile, data: garbage, reason: "meta.json"},
		{name: "broken result", file: resultFile, data: garbage, reason: "result.json"},
		{name: "broken snapshot line", file: marksFile, data: line, reason: "snapshots.jsonl line 1"},
		{name: "broken step line", file: stepsFile, data: line, listed: true, reason: "steps.jsonl line 1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			s := newStore(t, t.TempDir())
			kept, broken := record(t, s), record(t, s)
			path := filepath.Join(s.dir(broken), tt.file)
			must(t, os.WriteFile(path, tt.data, 0o600))

			list, unreadable, err := domain.SplitUnreadable(s.List(ctx, domain.TraceFilter{}))
			if err != nil {
				t.Fatal(err)
			}
			var got []domain.TraceID
			for _, sum := range list {
				got = append(got, sum.ID)
			}
			if !slices.Contains(got, kept) || slices.Contains(got, broken) != tt.listed {
				t.Errorf("List = %v, want %s and the broken %s listed = %v", got, kept, broken, tt.listed)
			}
			if !tt.listed && (len(unreadable) != 1 || unreadable[0].ID != string(broken) || unreadable[0].Path != s.dir(broken)) {
				t.Errorf("unreadable = %+v, want %s at %s", unreadable, broken, s.dir(broken))
			}
			_, unreadable, err = domain.SplitUnreadable(s.Get(ctx, broken))
			if err != nil || len(unreadable) != 1 || !bytes.Contains([]byte(unreadable[0].Err.Error()), []byte(tt.reason)) {
				t.Errorf("Get(broken) = unreadable %+v, %v, want the reason to name %q", unreadable, err, tt.reason)
			}
			if _, err := s.Get(ctx, kept); err != nil {
				t.Errorf("Get(kept) = %v, want no error", err)
			}
			if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, tt.data) {
				t.Errorf("the broken file changed to %q, %v", after, err)
			}
		})
	}
}

// 記録の途中のまま残ったトレースのステップの行が壊れていれば、完了できないので、記録中とは出さずに、読めないものとして返す。
func TestUnfinishedTraceWithABrokenStepIsUnreadable(t *testing.T) {
	ctx := t.Context()
	s := newStore(t, t.TempDir())
	header, steps, values, _ := sampleTrace()
	id, err := s.Create(ctx, header)
	if err != nil {
		t.Fatal(err)
	}
	must(t, s.AppendStep(ctx, id, steps[0], values[0]))
	if list, err := s.List(ctx, domain.TraceFilter{}); err != nil || len(list) != 1 || list[0].Finished {
		t.Fatalf("List while recording = %+v, %v, want one unfinished trace", list, err)
	}
	must(t, os.WriteFile(filepath.Join(s.dir(id), stepsFile), []byte("\x00\x00\n"), 0o600))
	list, unreadable, err := domain.SplitUnreadable(s.List(ctx, domain.TraceFilter{}))
	if err != nil || len(list) != 0 || len(unreadable) != 1 || unreadable[0].ID != string(id) {
		t.Errorf("List = %+v, unreadable %+v, %v, want only the unreadable %s", list, unreadable, err, id)
	}
}

// 値の1行が壊れても、ほかのステップの値は読める。壊れた行のステップの値は、「ない」ではなく、読めない行があることを返す。
func TestLoadValuesPastABrokenLine(t *testing.T) {
	ctx := t.Context()
	s := newStore(t, t.TempDir())
	header, steps, values, _ := sampleTrace()
	id, err := s.Create(ctx, header)
	if err != nil {
		t.Fatal(err)
	}
	for i := range steps {
		must(t, s.AppendStep(ctx, id, steps[i], values[i]))
	}
	path := filepath.Join(s.dir(id), valuesFile)
	lines, err := readLines(path)
	if err != nil {
		t.Fatal(err)
	}
	must(t, os.WriteFile(path, append(append(slices.Clone(lines[0]), '\n'), "\x00\x00\n"...), 0o600))

	if got, err := s.LoadValues(ctx, id, steps[0].ID); err != nil || !reflect.DeepEqual(got, values[0]) {
		t.Errorf("LoadValues of the readable step = %+v, %v, want %+v", got, err, values[0])
	}
	if _, err := s.LoadValues(ctx, id, steps[1].ID); err == nil || errors.Is(err, domain.ErrNotFound) {
		t.Errorf("LoadValues of the broken line's step = %v, want an error other than ErrNotFound", err)
	}
}

// 一覧と値を読むあいだにトレースが消されても、壊れているとは言わない。消えたトレースは一覧に出さず、開くと domain.ErrNotFound を返す。
func TestReadingWhileDeleting(t *testing.T) {
	ctx := t.Context()
	s := newStore(t, t.TempDir())
	var ids []domain.TraceID
	for range 300 {
		ids = append(ids, record(t, s))
	}
	var readers, deleter sync.WaitGroup
	done := make(chan struct{})
	deleter.Go(func() {
		for _, id := range ids {
			if err := s.Delete(ctx, id); err != nil {
				t.Error(err)
			}
		}
	})
	readers.Go(func() {
		for {
			if _, err := s.List(ctx, domain.TraceFilter{}); err != nil {
				t.Errorf("List while deleting = %v", err)
				return
			}
			select {
			case <-done:
				return
			default:
			}
		}
	})
	readers.Go(func() {
		for _, id := range ids {
			for {
				if _, err := s.Get(ctx, id); err != nil {
					if !errors.Is(err, domain.ErrNotFound) {
						t.Errorf("Get while deleting = %v", err)
					}
					break
				}
			}
		}
	})
	deleter.Wait()
	close(done)
	readers.Wait()
}
