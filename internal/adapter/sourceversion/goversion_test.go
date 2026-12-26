package sourceversion_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceversion"
)

func TestGoVersion(t *testing.T) {
	goMod := "module k8s.io/kubernetes\n\ngo 1.26.0\n"
	cases := []struct {
		name        string
		goVersion   string
		goMod       string
		want        string
		shouldError bool
	}{
		{name: ".go-version wins", goVersion: "1.26.2\n", goMod: goMod, want: "1.26.2"},
		{name: "go.mod go line", goMod: goMod, want: "1.26.0"},
		{name: "go.mod toolchain line", goMod: goMod + "\ntoolchain go1.26.3\n", want: "1.26.3"},
		{name: "toolchain with a suffix", goMod: goMod + "toolchain go1.26.3-custom\n", want: "1.26.3"},
		{name: "toolchain default falls back to go", goMod: goMod + "toolchain default\n", want: "1.26.0"},
		{name: "newer go line wins over older toolchain", goMod: "go 1.26.1\ntoolchain go1.26.0\n", want: "1.26.1"},
		{name: "release wins over language version", goMod: "go 1.26\ntoolchain go1.26rc1\n", want: "1.26rc1"},
		{name: "trailing comments", goMod: "go 1.25.0 // minimum\ntoolchain go1.26.2 // preferred\n", want: "1.26.2"},
		{name: "commented out line", goMod: "go 1.25.0\n// toolchain go1.27.0\n", want: "1.25.0"},
		{name: "release candidate", goVersion: "1.27rc1", want: "1.27rc1"},
		{name: "empty .go-version falls back to go.mod", goVersion: " \n", goMod: goMod, want: "1.26.0"},
		{name: "go.mod without a go line", goVersion: "", goMod: "module x\n", shouldError: true},
		{name: "nothing", goMod: "module x\n", shouldError: true},
		{name: "toolchain without go prefix", goMod: "go 1.26.0\ntoolchain 1.26.3\n", shouldError: true},
		{name: "option injection", goVersion: "--help", shouldError: true},
		{name: "spaces", goVersion: "1.26 && rm", shouldError: true},
		{name: "unknown suffix", goVersion: "1.26alpha1", shouldError: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{}
			if c.goVersion != "" {
				files[".go-version"] = c.goVersion
			}
			if c.goMod != "" {
				files["go.mod"] = c.goMod
			}
			got, err := sourceversion.GoVersionRules().Read(readFiles(files, nil))
			if c.shouldError {
				if err == nil {
					t.Errorf("Read = %+v, want an error", got)
				}
				return
			}
			if err != nil || got.Version != c.want {
				t.Errorf("Read = %+v, %v, want %q", got, err, c.want)
			}
		})
	}
}

// .go-version がない Kubernetes（v1.26.0 など）は、ビルドに使うイメージのタグ（build/build-image/cross/VERSION）から読む。タグは、書いたバージョンの
// https://github.com/kubernetes/kubernetes/blob/<バージョン>/build/build-image/cross/VERSION のもの。
func TestGoVersionFromCrossImage(t *testing.T) {
	const cross = "build/build-image/cross/VERSION"
	cases := []struct {
		name  string
		files map[string]string
		want  string // 空ならエラー。
	}{
		{"v1.23.0", map[string]string{cross: "v1.23.0-go1.17.3-bullseye.0\n", "go.mod": "go 1.16\n"}, "1.17.3"},
		{"v1.24.0-beta.0", map[string]string{cross: "v1.24.0-go1.18rc1-bullseye.0\n", "go.mod": "go 1.16\n"}, "1.18rc1"},
		{"v1.25.0", map[string]string{cross: "v1.25.0-go1.19-bullseye.0\n", "go.mod": "go 1.19\n"}, "1.19"},
		{"v1.22.0", map[string]string{cross: "v1.16.6-1\n", "go.mod": "go 1.16\n"}, "1.16.6"},
		{"first release has no .0", map[string]string{cross: "v1.15.0-1\n", "go.mod": "go 1.15\n"}, "1.15"},
		{"release candidate", map[string]string{cross: "v1.15.0-rc.1-1\n", "go.mod": "go 1.13\n"}, "1.15rc1"},
		{"v1.18 patch", map[string]string{cross: "v1.13.15-1\n", "go.mod": "go 1.13\n"}, "1.13.15"},
		{"legacy image", map[string]string{cross: "v1.15.15-legacy-1\n", "go.mod": "go 1.15\n"}, "1.15.15"},
		{"no go.mod", map[string]string{cross: "v1.12.1-2\n"}, "1.12.1"},
		{".go-version wins", map[string]string{".go-version": "1.26.6\n", cross: "v1.37.0-go1.26.5-bullseye.0\n"}, "1.26.6"},
		{"empty tag falls back to go.mod", map[string]string{cross: "\n", "go.mod": "go 1.16\n"}, "1.16"},
		{"no version in the tag", map[string]string{cross: "latest\n", "go.mod": "go 1.16\n"}, ""},
		{"option injection", map[string]string{cross: "v1.23.0-go--help\n"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := sourceversion.GoVersionRules().Read(readFiles(c.files, nil))
			if c.want == "" {
				if err == nil {
					t.Errorf("Read = %+v, want an error", got)
				}
				return
			}
			if err != nil || got.Version != c.want {
				t.Errorf("Read = %+v, %v, want %q", got, err, c.want)
			}
		})
	}
}

// readFiles は、files の中身を返し、ないパスには fs.ErrNotExist を、errs にあるパスにはそのエラーを返す read を作る。
func readFiles(files map[string]string, errs map[string]error) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		if err, ok := errs[name]; ok {
			return nil, err
		}
		b, ok := files[name]
		if !ok {
			return nil, fmt.Errorf("open %s: %w", name, fs.ErrNotExist)
		}
		return []byte(b), nil
	}
}

func TestGoVersionReadError(t *testing.T) {
	broken := errors.New("permission denied")
	// .go-version を読めないときは、go.mod にバージョンがあってもエラーにする（ないファイルとは見分ける）。
	_, err := sourceversion.GoVersionRules().Read(readFiles(map[string]string{"go.mod": "go 1.26.0\n"}, map[string]error{".go-version": broken}))
	if !errors.Is(err, broken) {
		t.Errorf("got %v, want an error wrapping %v", err, broken)
	}
}

// etcd 3.5 以前は build がファイル（ビルドのスクリプト）なので、build/build-image/cross/VERSION を読むと ENOTDIR になる。
// ないファイルと同じに飛ばして、go.mod を読む（https://github.com/etcd-io/etcd/blob/v3.5.4/build）。
func TestGoVersionWhenBuildIsAFile(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"build": "#!/usr/bin/env bash\n", "go.mod": "module go.etcd.io/etcd/v3\n\ngo 1.16\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := sourceversion.GoVersionRules().Read(func(name string) ([]byte, error) {
		return os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	})
	if err != nil || got.Version != "1.16" {
		t.Errorf("Read = %+v, %v, want 1.16", got, err)
	}
}

// go.mod に go の行がない etcd v3.4.8 以前と、go.mod のない v3.3 以前は、Makefile から読む。
func TestGoVersionFromMakefile(t *testing.T) {
	const noGoLine = "module go.etcd.io/etcd\n\nrequire github.com/bgentry/speakeasy v0.1.0\n"
	for name, c := range map[string]struct {
		files map[string]string
		want  string // 空ならエラー
	}{
		"etcd v3.4.0":              {map[string]string{"go.mod": noGoLine, "Makefile": "TEST_OPTS ?= PASSES='unit'\n\nGO_VERSION ?= 1.12.9\nETCD_VERSION ?= $(shell git rev-parse --short HEAD)\n"}, "1.12.9"},
		"etcd v3.2.24":             {map[string]string{"Makefile": "# GO_VERSION ?= 1.10.3\nGO_VERSION ?= 1.8.7\n"}, "1.8.7"},
		"go.mod is read first":     {map[string]string{"go.mod": "module m\n\ngo 1.17\n", "Makefile": "GO_VERSION ?= 1.12.17\n"}, "1.17"},
		"value of another command": {map[string]string{"Makefile": "GO_VERSION ?= $(shell cat .go-version)\n"}, ""},
		"no variable":              {map[string]string{"Makefile": "#   GO_VERSION=1.8.7 make build-docker-test\nMY_GO_VERSION = 1.9\n"}, ""},
		"not a version":            {map[string]string{"Makefile": "GO_VERSION = latest\n"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := sourceversion.GoVersionRules().Read(readFiles(c.files, nil))
			if got.Version != c.want || (err != nil) != (c.want == "") {
				t.Errorf("Read = %+v, %v, want %q", got, err, c.want)
			}
		})
	}
}

func TestGoVersionNoFiles(t *testing.T) {
	_, err := sourceversion.GoVersionRules().Read(readFiles(nil, nil))
	if err == nil || !strings.Contains(err.Error(), ".go-version or build/build-image/cross/VERSION or go.mod or Makefile or .travis.yml") {
		t.Errorf("got %v, want an error naming every file", err)
	}
}

// Makefile のない etcd v3.2.18 以前は、.travis.yml から読む。中身は、書いたタグの
// https://github.com/etcd-io/etcd/blob/<タグ>/.travis.yml の、go の項目の前後。
func TestGoVersionFromTravis(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		want  string // ソースに書かれたバージョン。空ならエラー。
	}{
		"etcd v3.0.17":               {map[string]string{".travis.yml": "sudo: false\n\ngo:\n  - 1.6.4\n\nenv:\n  matrix:\n   - TARGET=amd64\n"}, "1.6.4"},
		"etcd v3.1.12":               {map[string]string{".travis.yml": "services: docker\n\ngo:\n- \"1.8.7\"\n- tip\n\nnotifications:\n  on_success: never\n"}, "1.8.7"},
		"tip comes first":            {map[string]string{".travis.yml": "go:\n  - tip\n  - 1.x\n  - 1.9.7 # stable\n"}, "1.9.7"},
		"one value":                  {map[string]string{".travis.yml": "language: go\ngo: '1.10'\n"}, "1.10"},
		"list in one line":           {map[string]string{".travis.yml": "go: [master, \"1.8.7\"]\r\n"}, "1.8.7"},
		"go of a nested item":        {map[string]string{".travis.yml": "matrix:\n  include:\n  - go: 1.8.7\n"}, ""},
		"other lists are not read":   {map[string]string{".travis.yml": "go:\n  - tip\nenv:\n  - 1.8.7\n"}, ""},
		"other keys are not read":    {map[string]string{".travis.yml": "go_import_path: github.com/coreos/etcd\n"}, ""},
		"the Makefile is read first": {map[string]string{"Makefile": "GO_VERSION ?= 1.10.3\n", ".travis.yml": "go:\n- 1.10.4\n"}, "1.10.3"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := sourceversion.GoVersionRules().Read(readFiles(c.files, nil))
			if got.Declared != c.want || (err != nil) != (c.want == "") {
				t.Errorf("Read = %+v, %v, want %q", got, err, c.want)
			}
		})
	}
}

// arm64 の公式の配布がない Go は 1.8.7 に置き換え、理由を持たせる。配布のある Go はそのまま使う。
func TestGoVersionReplacement(t *testing.T) {
	for _, c := range []struct{ name, tag, declared, want string }{
		{"Kubernetes v1.6.0", "v1.7.5-2", "1.7.5", "1.8.7"},
		{"Kubernetes v1.8.0", "v1.8.3-2", "1.8.3", "1.8.7"},
		{"the oldest arm64 release", "v1.8.5-1", "1.8.5", "1.8.5"},
		{"Kubernetes v1.9.0", "v1.9.2-1", "1.9.2", "1.9.2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := sourceversion.GoVersionRules().Read(readFiles(map[string]string{"build/build-image/cross/VERSION": c.tag + "\n"}, nil))
			if err != nil || got.Version != c.want || got.Declared != c.declared {
				t.Errorf("Read = %+v, %v, want Go %s instead of %s", got, err, c.want, c.declared)
			}
			if replaced := c.want != c.declared; got.Replaced() != replaced || (got.Reason != "") != replaced {
				t.Errorf("Read = %+v (replaced %v), want a reason only if it is replaced", got, got.Replaced())
			}
		})
	}
}
