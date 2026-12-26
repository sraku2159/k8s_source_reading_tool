package builtin

import (
	"context"
	"errors"
	"fmt"
	"path"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// memoryFiles は、パスから中身への表を読む SourceFiles。broken のファイルとディレクトリは、読めないエラーにする。
type memoryFiles struct {
	files  map[string]string
	broken string
}

func (m memoryFiles) ReadFile(_ context.Context, _ domain.ResolvedSource, name string) ([]byte, error) {
	if name == m.broken {
		return nil, errors.New("git: exit status 128")
	}
	b, ok := m.files[name]
	if !ok {
		return nil, fmt.Errorf("%s: %w", name, domain.ErrNotFound)
	}
	return []byte(b), nil
}

func (m memoryFiles) ListDir(_ context.Context, _ domain.ResolvedSource, dir string) ([]domain.DirEntry, error) {
	if dir == m.broken {
		return nil, errors.New("git: exit status 128")
	}
	var out []domain.DirEntry
	for name := range m.files {
		if path.Dir(name) == dir {
			out = append(out, domain.DirEntry{Name: path.Base(name)})
		}
	}
	if out == nil {
		return nil, fmt.Errorf("%s: %w", dir, domain.ErrNotFound)
	}
	return out, nil
}

// どの書き方で置くかは、参照先のソースにあるもので決まる。どれでも置けなければ、いちばん先まで確かめられた書き方の
// 理由を返す。
func TestPlaceTriesVariantsInOrder(t *testing.T) {
	const pkg = "k8s.io/kubernetes/a"
	entry := func(fn, expr string, requires ...requirement) definition {
		return definition{
			probe: domain.Probe{ID: "p", Function: pkg + "." + fn, Extract: []domain.Extraction{{Name: "v", Expr: expr}}},
			point: domain.ProbeEntry, pkg: pkg, fn: fn, requires: requires,
		}
	}
	d := entry("New", "x")
	d.variants = []definition{
		entry("Old", "x.F", requirement{pkg: pkg, typ: "T", field: "F"}),
		entry("Old", "x.G"),
	}
	const newAndOld = "package a\ntype T struct{ F int }\nfunc New(x T) {}\nfunc Old(x T) {}\n"
	for name, tc := range map[string]struct {
		files  memoryFiles
		expr   string // 置けた書き方の式。空なら置けない
		reason domain.UnplacedReason
		tried  string // 置けなかったときの書き方の関数
	}{
		"the definition first":     {files: memoryFiles{files: map[string]string{"a/a.go": newAndOld}}, expr: "x"},
		"a variant by its type":    {files: memoryFiles{files: map[string]string{"a/a.go": "package a\ntype T struct{ F int }\nfunc Old(x T) {}\n"}}, expr: "x.F"},
		"the next variant":         {files: memoryFiles{files: map[string]string{"a/a.go": "package a\ntype T struct{ G int }\nfunc Old(x T) {}\n"}}, expr: "x.G"},
		"no function":              {files: memoryFiles{files: map[string]string{"a/a.go": "package a\n"}}, reason: domain.UnplacedFunctionMissing, tried: "New"},
		"the furthest reason":      {files: memoryFiles{files: map[string]string{"a/a.go": "package a\nfunc Old(y int) {}\n"}}, reason: domain.UnplacedVariableMissing, tried: "Old"},
		"an unreadable file stops": {files: memoryFiles{files: map[string]string{"a/a.go": newAndOld}, broken: "a/a.go"}, reason: domain.UnplacedSourceUnreadable, tried: "New"},
	} {
		pl := place(context.Background(), newSourceReader(tc.files, domain.ResolvedSource{}), d)
		if tc.expr != "" {
			if pl.err != nil || pl.probe.Extract[0].Expr != tc.expr {
				t.Errorf("%s: place() = %+v, %v, want the expression %s", name, pl.probe, pl.err, tc.expr)
			}
			continue
		}
		if pl.err == nil {
			t.Errorf("%s: placed %+v, want %s", name, pl.probe, tc.reason)
			continue
		}
		if u := unplacedOf(pl.def, pl.err); u.Reason != tc.reason || u.Probe.Function != pkg+"."+tc.tried {
			t.Errorf("%s: unplaced %s because of %s, want %s because of %s", name, u.Probe.Function, u.Reason, tc.tried, tc.reason)
		}
	}
}

// generated の定義は、requires の型があり、absent の型がないときだけ返す。
func TestPlaceChecksTheTypesOfGenerated(t *testing.T) {
	const pkg = "k8s.io/kubernetes/a"
	d := definition{probe: domain.Probe{ID: "p", Function: pkg + ".(*T).Add"}, point: domain.ProbeEntry, pkg: pkg, recv: "T", fn: "Add",
		generated: true, requires: []requirement{{pkg: pkg, typ: "T", field: "Interface"}, {pkg: pkg, typ: "Wrapper", field: "T", absent: true}}}
	for src, want := range map[string]bool{
		"package a\ntype T struct{ Interface }\n":                            true,
		"package a\ntype T struct{ other int }\n":                            false,
		"package a\ntype T struct{ Interface }\ntype Wrapper struct{ *T }\n": false,
	} {
		r := newSourceReader(memoryFiles{files: map[string]string{"a/a.go": src}}, domain.ResolvedSource{})
		if pl := place(context.Background(), r, d); (pl.err == nil) != want {
			t.Errorf("place() in %q = %v, want placed %v", src, pl.err, want)
		}
	}
}

// 直下が1つのモジュールの etcd は、ファイルの場所が同じでも、go.mod のモジュールのパッケージだけを候補にする。
func TestRootModulePackage(t *testing.T) {
	const v34, v33 = "go.etcd.io/etcd/mvcc", "github.com/coreos/etcd/mvcc"
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"3.4":             {map[string]string{"go.mod": "module go.etcd.io/etcd\n\ngo 1.12\n"}, v34},
		"3.3":             {nil, v33},
		"another version": {map[string]string{"go.mod": "module go.etcd.io/etcd/v3\n"}, ""},
	} {
		for _, pkg := range []string{v34, v33} {
			dirs, err := newSourceReader(memoryFiles{files: tc.files}, domain.ResolvedSource{}).packageDirs(context.Background(), pkg)
			if err != nil || (len(dirs) == 1 && dirs[0] == "mvcc") != (pkg == tc.want) {
				t.Errorf("%s: packageDirs(%s) = %v, %v, want the package %q", name, pkg, dirs, err, tc.want)
			}
		}
	}
	if _, err := newSourceReader(memoryFiles{broken: "go.mod"}, domain.ResolvedSource{}).packageDirs(context.Background(), v34); err == nil {
		t.Error("packageDirs succeeded without reading go.mod")
	}
}

func TestHasField(t *testing.T) {
	f, err := parseGo([]byte("package a\ntype (\n\tT[K any] struct {\n\t\t*b.Embedded[K]\n\t\tx, y int\n\t}\n\tI interface{ x() }\n)\n"))
	if err != nil {
		t.Fatal(err)
	}
	for q, want := range map[[2]string]bool{
		{"T", "Embedded"}: true, {"T", "y"}: true, {"T", "b"}: false, {"I", "x"}: false, {"U", "x"}: false,
	} {
		if got := f.hasField(q[0], q[1]); got != want {
			t.Errorf("hasField(%s, %s) = %v, want %v", q[0], q[1], got, want)
		}
	}
}
