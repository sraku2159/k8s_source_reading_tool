package contract

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// BuilderFixture は Builder の契約テストの入力。
type BuilderFixture struct {
	Builder port.Builder
	// Source はビルドに使うソースコード。Dir は絶対パス、GoVersion は空でないバージョンにする。
	Source domain.BuildSource
	// Target は、この方法でビルドできる対象。
	Target string
	// OtherGoVersion は、Source.GoVersion と違う Go のバージョン。
	OtherGoVersion string
}

// RunBuilder は Builder の契約テスト。計画はコマンドを組み立てるだけなので、ここではコマンドを実行しない。
// ビルドが通ることは、本物の実装の受入テストで確かめる。
func RunBuilder(t *testing.T, newFixture func(t *testing.T) BuilderFixture) {
	t.Run("PlanShape", func(t *testing.T) {
		f := newFixture(t)
		p, err := f.Builder.Plan(f.Source, f.Target)
		must(t, err, "Plan")
		if !reflect.DeepEqual(p.Source, f.Source) || p.Target != f.Target {
			t.Errorf("Plan returned source %+v and target %q, want %+v and %q", p.Source, p.Target, f.Source, f.Target)
		}
		if len(p.Command.Args) == 0 {
			t.Error("Plan returned no command")
		}
		if p.Command.Dir != f.Source.Dir {
			t.Errorf("command runs in %q, want the source directory %q", p.Command.Dir, f.Source.Dir)
		}
		if p.Command.Stdin != nil || p.Command.Stdout != nil || p.Command.Stderr != nil {
			t.Error("command has its own stdin, stdout or stderr; the supervisor connects them to the build log")
		}
		if !filepath.IsAbs(p.Binary) || !within(f.Source.Dir, p.Binary) {
			t.Errorf("binary %q is not an absolute path inside the source directory %q", p.Binary, f.Source.Dir)
		}
		if !mentions(p.Command, f.Source.GoVersion) {
			t.Errorf("command %q with env %q does not use Go %s", p.Command.Args, p.Command.Env, f.Source.GoVersion)
		}
	})

	t.Run("SameInputSamePlan", func(t *testing.T) {
		f := newFixture(t)
		a, err := f.Builder.Plan(f.Source, f.Target)
		must(t, err, "Plan")
		b, err := f.Builder.Plan(f.Source, f.Target)
		must(t, err, "Plan again")
		if !reflect.DeepEqual(a, b) {
			t.Errorf("Plan returned different plans for the same input:\n%+v\n%+v", a, b)
		}
	})

	t.Run("UsesTheGoVersionOfTheSource", func(t *testing.T) {
		f := newFixture(t)
		other := f.Source
		other.GoVersion = f.OtherGoVersion
		p, err := f.Builder.Plan(other, f.Target)
		must(t, err, "Plan with another Go version")
		if !mentions(p.Command, f.OtherGoVersion) {
			t.Errorf("command %q with env %q does not use Go %s", p.Command.Args, p.Command.Env, f.OtherGoVersion)
		}
	})

	t.Run("AppliesTheOverlay", func(t *testing.T) {
		f := newFixture(t)
		p, err := f.Builder.Plan(f.Source, f.Target)
		must(t, err, "Plan")
		if mentions(p.Command, "-overlay") {
			t.Errorf("command %q with env %q passes -overlay without an edit", p.Command.Args, p.Command.Env)
		}
		edited := f.Source
		edited.Edit, edited.Overlay = "abc", filepath.Join(f.Source.Dir, "_kaidoku", "edits", "abc", "overlay.json")
		p, err = f.Builder.Plan(edited, f.Target)
		must(t, err, "Plan with an edit")
		if !passesFlag(p.Command, "-overlay="+edited.Overlay) {
			t.Errorf("command %q with env %q does not pass -overlay=%s", p.Command.Args, p.Command.Env, edited.Overlay)
		}
		relative := edited
		relative.Overlay = "edits/overlay.json"
		_, err = f.Builder.Plan(relative, f.Target)
		expectErrorIs(t, err, domain.ErrInvalidPath, "Plan with a relative overlay")
		half := f.Source
		half.Edit = "abc"
		_, err = f.Builder.Plan(half, f.Target)
		expectErrorIs(t, err, domain.ErrInvalidArgument, "Plan with an edit but no overlay")
	})

	t.Run("InvalidInput", func(t *testing.T) {
		f := newFixture(t)
		relative := f.Source
		relative.Dir = "relative/dir"
		noGo := f.Source
		noGo.GoVersion = ""
		for what, in := range map[string]struct {
			src    domain.BuildSource
			target string
			want   error
		}{
			"a relative source directory": {relative, f.Target, domain.ErrInvalidPath},
			"no Go version":               {noGo, f.Target, domain.ErrInvalidArgument},
			"an empty target":             {f.Source, "", domain.ErrInvalidArgument},
		} {
			_, err := f.Builder.Plan(in.src, in.target)
			expectErrorIs(t, err, in.want, "Plan with "+what)
		}
	})
}

// within は、path が dir の中（dir 自身は含まない）を指すかを返す。
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, "../")
}

// passesFlag は、flag が引数の1つそのものか、GOFLAGS の環境変数の、空白で区切った1つかを返す。
func passesFlag(c domain.Command, flag string) bool {
	if slices.Contains(c.Args, flag) {
		return true
	}
	return slices.ContainsFunc(c.Env, func(e string) bool {
		v, ok := strings.CutPrefix(e, "GOFLAGS=")
		return ok && slices.Contains(strings.Fields(v), flag)
	})
}

// mentions は、コマンドの引数か環境変数のどれかが、Go のバージョン v を含むかを返す。
func mentions(c domain.Command, v string) bool {
	return slices.ContainsFunc(slices.Concat(c.Args, c.Env), func(s string) bool { return strings.Contains(s, v) })
}
