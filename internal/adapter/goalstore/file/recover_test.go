package file

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 番号のファイル（.seq）をなくしても、古いものに戻しても、壊しても、次に作るゴールは、前からあるゴールを上書きしない。番号は、
// 残っているゴールの番号と、ゴールを最後に残したときの番号より大きくなる。
func TestCreateNeverReplacesAnExistingGoal(t *testing.T) {
	for name, damage := range map[string]func(path string) error{
		"missing":              os.Remove,
		"restored from backup": func(path string) error { return os.WriteFile(path, []byte("1\n"), 0o600) },
		"empty":                func(path string) error { return os.WriteFile(path, nil, 0o600) },
		"broken":               func(path string) error { return os.WriteFile(path, []byte("\x00\x00"), 0o600) },
		"negative":             func(path string) error { return os.WriteFile(path, []byte("-9\n"), 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			s, err := New(root)
			if err != nil {
				t.Fatal(err)
			}
			titles := map[domain.GoalID]string{}
			for _, title := range []string{"first", "second", "third"} {
				id, err := s.Create(t.Context(), domain.Goal{Title: title})
				if err != nil {
					t.Fatal(err)
				}
				titles[id] = title
			}
			// 読めないゴールも、番号を使っているものとして数える。
			if err := os.WriteFile(s.goalPath("goal-3"), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			delete(titles, "goal-3")
			g, err := s.Get(t.Context(), "goal-1")
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Update(t.Context(), g); err != nil { // goal-1 を番号 4 で残す
				t.Fatal(err)
			}
			if err := damage(filepath.Join(root, seqFileName)); err != nil {
				t.Fatal(err)
			}

			id, err := s.Create(t.Context(), domain.Goal{Title: "new"})
			if err != nil {
				t.Fatalf("Create after the number file is damaged = %v", err)
			}
			if id != "goal-5" {
				t.Errorf("Create = %s, want goal-5 (after the number of goal-3 and the last update)", id)
			}
			titles[id] = "new"
			for id, want := range titles {
				if got, err := s.Get(t.Context(), id); err != nil || got.Title != want {
					t.Errorf("Get(%s) = %q, %v, want %q", id, got.Title, err, want)
				}
			}
			if b, err := os.ReadFile(s.goalPath("goal-3")); err != nil || string(b) != "{" {
				t.Errorf("the unreadable goal = %q, %v, want it untouched", b, err)
			}
		})
	}
}
