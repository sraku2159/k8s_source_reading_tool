package main

import (
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/recordscopy"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 記録の保存先は、-records の指定、前の up で使った所の順に決める。前の所に記録がなければ、空で始めずに断る。
func TestChooseRecords(t *testing.T) {
	state, mac := t.TempDir(), filepath.Join(t.TempDir(), "new", "kaidoku")
	choose := func(opts upOptions) (recordsChoice, error) {
		opts.state = state
		return chooseRecords(opts)
	}
	if got, err := choose(upOptions{}); err != nil || got != (recordsChoice{}) {
		t.Errorf("first up = %+v, %v, want the volume", got, err)
	}
	got, err := choose(upOptions{records: mac})
	if err != nil {
		t.Fatal(err)
	}
	// 一時ディレクトリがシンボリックリンクの下にあるとき（macOS）は、たどった先のパスになる。
	if want, err := filepath.EvalSymlinks(mac); err != nil || got != (recordsChoice{dir: want}) {
		t.Errorf("up -records = %+v, want %s made and chosen (%v)", got, want, err)
	}
	if err := chosenRecords(state).Save(got.dir); err != nil {
		t.Fatal(err)
	}

	// 外付けのディスクを外したときのように、前の保存先に記録がない。
	if _, err := choose(upOptions{}); err == nil || !strings.Contains(err.Error(), "-records-in-volume") {
		t.Errorf("up without the previous records = %v, want an error which tells what to do", err)
	}
	if err := os.Mkdir(filepath.Join(got.dir, recordscopy.Dir), 0o700); err != nil {
		t.Fatal(err)
	}
	want := recordsChoice{dir: got.dir, previous: got.dir, remembered: true}
	if got, err := choose(upOptions{}); err != nil || got != want {
		t.Errorf("next up = %+v, %v, want %+v", got, err, want)
	}
	if got, err := choose(upOptions{recordsInVolume: true}); err != nil || got != (recordsChoice{previous: want.dir}) {
		t.Errorf("up -records-in-volume = %+v, %v, want the volume", got, err)
	}
	if err := chosenRecords(state).Save(""); err != nil {
		t.Fatal(err)
	}
	if got, err := choose(upOptions{}); err != nil || got != (recordsChoice{}) {
		t.Errorf("up after going back = %+v, %v, want the volume", got, err)
	}
}

func TestParseUpRecords(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "Dockerfile"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	opts, err := parseUpOptions(upCommand, []string{"-context", repo, "-records", "rel"}, io.Discard)
	if err != nil || !filepath.IsAbs(opts.records) || filepath.Base(opts.records) != "rel" {
		t.Errorf("-records rel = %q, %v, want an absolute path", opts.records, err)
	}
	if _, err := parseUpOptions(upCommand, []string{"-context", repo, "-records", "rel", "-records-in-volume"}, io.Discard); err == nil {
		t.Error("up accepted both -records and -records-in-volume")
	}
}

// -records のコマンドは、バックエンドのコンテナだけに付き、バックエンドの指定として受け付けられる。保存先は共有ボリュームの外にある。
func TestBackendBoxTakesTheRecordsDirectory(t *testing.T) {
	_, set := phase1Set(t)
	command := commandWithRecords(boxCommand)
	for _, b := range set.Boxes {
		cmd := command(set, b)
		if b.Name != backendBox {
			if !slices.Equal(cmd, boxCommand(set, b)) {
				t.Errorf("box %s runs %q, want it without -records", b.Name, cmd)
			}
			continue
		}
		opts, err := parseBackendBoxOptions(cmd[2:], io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if want := path.Join(recordsMount, recordscopy.Dir); opts.recordsDir != want || within(opts.recordsDir, sharedDir) {
			t.Errorf("records directory = %q, want %q off the shared volume", opts.recordsDir, want)
		}
	}
}

// 記録の保存先を指定すると、ゴール、トレース、ソースの書き換えはそこに書き、作業用のディレクトリには書かない。なければ作らずに断る。
func TestRecordsGoToTheChosenDirectory(t *testing.T) {
	env := Env{WorkDir: t.TempDir(), RecordsDir: t.TempDir()}
	traces, err := traceStores.Select(env, map[string]string{"tracestore": "file"})
	if err != nil {
		t.Fatal(err)
	}
	goals, err := goalStores.Select(env, map[string]string{"goalstore": "file"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sourceEdits.Select(env, map[string]string{"sourceedits": "file"}); err != nil {
		t.Fatal(err)
	}
	id, err := traces.Create(t.Context(), domain.TraceHeader{})
	if err != nil {
		t.Fatal(err)
	}
	goal, err := goals.Create(t.Context(), domain.Goal{Title: "読む"})
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"traces/" + string(id), "goals/" + string(goal), "edit-versions"} {
		if _, err := os.Stat(filepath.Join(env.RecordsDir, rel)); err != nil {
			t.Errorf("%s is not in the records directory: %v", rel, err)
		}
	}
	if left, err := os.ReadDir(env.WorkDir); err != nil || len(left) != 0 {
		t.Errorf("the work directory has %v, %v, want nothing", left, err)
	}
	if err := checkRecordsDir(filepath.Join(env.RecordsDir, "missing")); err == nil {
		t.Error("checkRecordsDir accepted a missing directory")
	}
}
