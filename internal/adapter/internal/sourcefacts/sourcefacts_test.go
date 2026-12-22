package sourcefacts_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcefacts"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func has(fact domain.FactKey) domain.Condition {
	return domain.Condition{Fact: fact, Op: domain.OpPresent}
}

func contains(fact domain.FactKey, text string) domain.Condition {
	return domain.Condition{Fact: fact, Op: domain.OpContains, Value: text}
}

var candidates = []domain.Candidate[int]{
	{ID: "server", When: []domain.Condition{has("file:server/go.mod")}, Value: 1},
	{ID: "marked", When: []domain.Condition{contains("file:build.sh", "DBG"), has("file:hack")}, Value: 2},
	{ID: "plain", When: []domain.Condition{contains("file:build.sh", "make")}, Value: 3},
}

func TestSelect(t *testing.T) {
	file := func(body string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(body)} }
	for name, tc := range map[string]struct {
		tree fstest.MapFS
		want string
	}{
		"the first candidate that fits": {fstest.MapFS{"server/go.mod": file(""), "build.sh": file("make")}, "server"},
		"text and a directory":          {fstest.MapFS{"build.sh": file("make DBG=1"), "hack/a": file("")}, "marked"},
		"one condition does not hold":   {fstest.MapFS{"build.sh": file("make DBG=1")}, "plain"},
		"no candidate":                  {fstest.MapFS{"build.sh": file("bazel")}, ""},
	} {
		sel, err := sourcefacts.Select(candidates, sourcefacts.Files(tc.tree))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := ""
		if sel.Chosen != nil {
			got = sel.Chosen.ID
		}
		if got != tc.want || (tc.want == "") != (sourcefacts.Reason(sel) != "") {
			t.Errorf("%s: chose %q (reason %q), want %q", name, got, sourcefacts.Reason(sel), tc.want)
		}
	}
}

// 理由には、足りない条件を書き、ファイルの中身は書かない。
func TestReasonOmitsFileContents(t *testing.T) {
	tree := fstest.MapFS{"build.sh": &fstest.MapFile{Data: []byte("secret contents")}}
	for _, tc := range []struct {
		cand domain.Candidate[int]
		want string
	}{
		{candidates[2], `the nearest candidate is "plain": file:build.sh contains "make" does not hold`},
		{candidates[0], `the nearest candidate is "server": needs file:server/go.mod present, but file:server/go.mod is absent`},
	} {
		sel, err := sourcefacts.Select([]domain.Candidate[int]{tc.cand}, sourcefacts.Files(tree))
		if err != nil {
			t.Fatal(err)
		}
		if got := sourcefacts.Reason(sel); got != tc.want {
			t.Errorf("Reason = %q, want %q", got, tc.want)
		}
	}
}

// 要らない事実は調べず、同じ事実は1回だけ調べる。
func TestSelectLooksUpEachFactOnce(t *testing.T) {
	var asked []domain.FactKey
	lookup := func(key domain.FactKey) (string, bool, error) {
		asked = append(asked, key)
		return "make", key == "file:build.sh", nil
	}
	if sel, err := sourcefacts.Select(candidates, lookup); err != nil || sel.Chosen == nil || sel.Chosen.ID != "plain" {
		t.Fatalf("Select = %+v, %v; want plain", sel, err)
	}
	if want := []domain.FactKey{"file:server/go.mod", "file:build.sh"}; !slices.Equal(asked, want) {
		t.Errorf("asked %v, want %v", asked, want)
	}
}

func TestSelectReturnsLookupErrors(t *testing.T) {
	denied := func(domain.FactKey) (string, bool, error) { return "", false, fs.ErrPermission }
	if _, err := sourcefacts.Select(candidates, denied); !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), "file:server/go.mod") {
		t.Errorf("Select = %v, want ErrPermission for file:server/go.mod", err)
	}
}

// 途中のパスがファイルなら、その先のファイルは「なかった」とする。
func TestFilesUnderAFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "build"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := sourcefacts.Files(os.DirFS(dir))("file:build/dependencies.yaml"); ok || err != nil {
		t.Errorf("a file under a file: ok = %v, err = %v; want absent", ok, err)
	}
}

func TestFilesRejectsOtherFacts(t *testing.T) {
	for _, key := range []domain.FactKey{"flag:--a", "file:", "file:.", "file:../a", "file:/etc/passwd", "a"} {
		if _, _, err := sourcefacts.Files(fstest.MapFS{})(key); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: err = %v, want ErrInvalidArgument", key, err)
		}
	}
}
