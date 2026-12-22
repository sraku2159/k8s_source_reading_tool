package gopls

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestBuiltinAcceptsGo(t *testing.T) {
	for version, want := range map[string]bool{"1.19": false, "1.20.14": false, "1.21rc1": true, "1.21": true, "1.26.2": true} {
		if got := Builtin().AcceptsGo(version); got != want {
			t.Errorf("AcceptsGo(%s) = %v, want %v", version, got, want)
		}
	}
}

func TestLoadDefinitionRejectsInvalidFiles(t *testing.T) {
	const valid = "oldestGo: '1.21'\nreadings: [{id: a, mode: module}]\n"
	if _, err := LoadDefinition([]byte(valid)); err != nil {
		t.Fatalf("LoadDefinition of a valid file: %v", err)
	}
	reading := func(r string) string { return "oldestGo: '1.21'\nreadings: [" + r + "]\n" }
	for name, body := range map[string]string{
		"not yaml":                       "readings: [",
		"unknown field":                  valid + "oldest: '1.20'\n",
		"no oldestGo":                    "readings: [{id: a, mode: module}]\n",
		"oldestGo with go":               strings.Replace(valid, "1.21", "go1.21", 1),
		"import path outside the source": valid + "importPaths: [{file: ../go.mod, prefix: module}]\n",
		"import path without a prefix":   valid + "importPaths: [{file: go.mod}]\n",
		"no readings":                    "oldestGo: '1.21'\n",
		"no ID":                          reading("{mode: module}"),
		"duplicate IDs":                  reading("{id: a, mode: module}, {id: a, mode: module}"),
		"unknown mode":                   reading("{id: a, mode: bazel}"),
		"module with a vendorDir":        reading("{id: a, mode: module, vendorDir: vendor}"),
		"module with an importPath":      reading("{id: a, mode: module, importPath: x}"),
		"gopath with a vendorDir":        reading("{id: a, mode: gopath, importPath: x, vendorDir: vendor}"),
		"gopath without an import path":  reading("{id: a, mode: gopath}"),
		"gopath outside GOPATH":          reading("{id: a, mode: gopath, importPath: ../x}"),
		"gopath-vendor without paths":    reading("{id: a, mode: gopath-vendor}"),
		"vendorDir outside the source":   reading("{id: a, mode: gopath-vendor, importPath: x, vendorDir: /etc}"),
		"unknown operator":               reading("{id: a, mode: module, conditions: [{fact: 'file:a', op: newer}]}"),
		"unknown fact":                   reading("{id: a, mode: module, conditions: [{fact: 'flag:--a', op: present}]}"),
		"file outside the source":        reading("{id: a, mode: module, conditions: [{fact: 'file:../a', op: present}]}"),
		"broken glob":                    reading("{id: a, mode: module, conditions: [{fact: 'links:a/[', op: present}]}"),
		"links outside the source":       reading("{id: a, mode: module, conditions: [{fact: 'links:../*', op: present}]}"),
		"import path of a subdirectory":  "importPaths: [{file: go.mod, prefix: module}]\n" + reading("{id: a, mode: module, conditions: [{fact: 'import-path:server', op: present}]}"),
		"import path without lines":      reading("{id: a, mode: module, conditions: [{fact: 'import-path:root', op: present}]}"),
	} {
		if _, err := LoadDefinition([]byte(body)); err == nil {
			t.Errorf("%s: LoadDefinition returned no error", name)
		}
	}
	if _, err := LoadDefinition([]byte(reading("{id: a, mode: bazel}"))); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("LoadDefinition with an unknown mode = %v, want ErrInvalidArgument", err)
	}
}

// 組み込みでない定義でも、条件で選び、どれも合わなければ足りない事実を理由に出す。
func TestReadingOfAnotherDefinition(t *testing.T) {
	d, err := LoadDefinition([]byte(`{"oldestGo": "1.21", "readings": [
		{"id": "bazel", "conditions": [{"fact": "file:WORKSPACE", "op": "contains", "value": "go_repository"}],
		 "mode": "gopath", "importPath": "example.com/x"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := gopathPlan{importPath: "example.com/x", link: "src/example.com/x"}
	if got, ok, err := d.planGOPATH(fstest.MapFS{"WORKSPACE": file("go_repository()\n")}); err != nil || !ok || got != want {
		t.Errorf("planGOPATH = %+v, %v, %v; want %+v", got, ok, err, want)
	}
	if _, _, err := d.planGOPATH(fstest.MapFS{"go.mod": file("module x\n")}); err == nil || !strings.Contains(err.Error(), "file:WORKSPACE is absent") {
		t.Errorf("planGOPATH of a source that fits no reading = %v, want the missing fact", err)
	}
}

// links の事実の値は、合ったリンクの名前を空白でつないだもの。gopath-vendor は、定義の vendorDir を GOPATH の src にする。
func TestReadingByLinks(t *testing.T) {
	d, err := LoadDefinition([]byte(`{"oldestGo": "1.21", "readings": [
		{"id": "deps", "conditions": [{"fact": "links:deps/*", "op": "equals", "value": "deps/a deps/b"}],
		 "mode": "gopath-vendor", "importPath": "example.com/x", "vendorDir": "deps"}, {"id": "other", "mode": "module"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	tree := fstest.MapFS{"src/a/a.go": file("package a\n"), "src/b/b.go": file("package b\n"), "deps/a": link("../src/a"), "deps/b": link("../src/b")}
	want := gopathPlan{importPath: "example.com/x", link: "src", target: "deps"}
	if got, ok, err := d.planGOPATH(tree); err != nil || !ok || got != want {
		t.Errorf("planGOPATH = %+v, %v, %v; want %+v", got, ok, err, want)
	}
}

// New は、Config.Definition で渡した定義を使う。
func TestNewUsesTheDefinition(t *testing.T) {
	d, err := LoadDefinition([]byte(`{"oldestGo": "1.21", "readings": [{"id": "a", "mode": "gopath", "importPath": "example.com/x"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	n, err := New(Config{Root: t.TempDir(), GOPATHDir: t.TempDir(), Definition: d})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join("src", "example.com", "x"); !strings.HasSuffix(n.layout.dir, want) {
		t.Errorf("gopls opens %s, want a directory that ends with %s", n.layout.dir, want)
	}
}

// deniedFS は、name だけを読めなくした FS。
type deniedFS struct {
	fs.FS
	name string
}

func (d deniedFS) Open(name string) (fs.File, error) {
	if name == d.name {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return d.FS.Open(name)
}

// 読めないファイルは「ない」とみなさない。先の候補で決まれば、あとの候補のファイルは読まない。
func TestReadingOfUnreadableFiles(t *testing.T) {
	tree := fstest.MapFS{"go.mod": file("module example.com/x\n"), "vendor/modules.txt": file("# a v1\n")}
	denied := deniedFS{FS: tree, name: "vendor/modules.txt"}
	if _, _, err := Builtin().planGOPATH(denied); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("planGOPATH = %v, want ErrPermission", err)
	}
	// staging へのリンクがなければ、import パスを読まずに決まる。
	explicit := fstest.MapFS{"go.mod": tree["go.mod"], "vendor/modules.txt": file("# a v1\n## explicit\n")}
	if _, ok, err := Builtin().planGOPATH(deniedFS{FS: explicit, name: "go.mod"}); ok || err != nil {
		t.Errorf("planGOPATH with an explicit vendor = %v, %v; want the module mode", ok, err)
	}
	tree["go.work"] = file("go 1.24\n")
	if _, ok, err := Builtin().planGOPATH(denied); ok || err != nil {
		t.Errorf("planGOPATH with go.work = %v, %v; want the module mode", ok, err)
	}
}
