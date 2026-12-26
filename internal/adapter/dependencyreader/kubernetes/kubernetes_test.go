package kubernetes_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/dependencyreader/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// testdata/<タグ>/ のファイルは、kubernetes/kubernetes のそのタグの同じパスのファイルをそのまま取ったもの
// （https://raw.githubusercontent.com/kubernetes/kubernetes/<タグ>/<パス>）。

func testdataDir(t *testing.T, tag string) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("testdata", tag))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestContract(t *testing.T) {
	contract.RunDependencyReader(t, func(t *testing.T) contract.DependencyReaderFixture {
		return contract.DependencyReaderFixture{
			Reader:      kubernetes.New(kubernetes.Files),
			Dir:         testdataDir(t, "v1.36.0"),
			Name:        "etcd",
			Version:     "3.6.8",
			MissingName: "no-such-dependency",
		}
	})
}

func TestReadEtcd(t *testing.T) {
	tests := []struct {
		tag, version, file string
		line               int
		text               string // 返した行の中身。
	}{
		// v1.15.0 には build/dependencies.yaml がない。
		{"v1.15.0", "3.3.10", "hack/lib/etcd.sh", 19, "ETCD_VERSION=${ETCD_VERSION:-3.3.10}"},
		{"v1.36.0", "3.6.8", "build/dependencies.yaml", 67, "version: 3.6.8"},
		{"v1.37.0", "3.7.0", "build/dependencies.yaml", 67, "version: 3.7.0"},
	}
	for _, tt := range tests {
		t.Run(tt.tag, func(t *testing.T) {
			dir := testdataDir(t, tt.tag)
			got, err := kubernetes.New(kubernetes.Files).Read(context.Background(), dir, "etcd")
			if err != nil {
				t.Fatal(err)
			}
			want := domain.DependencyVersion{Name: "etcd", Version: tt.version, File: tt.file, Line: tt.line}
			if got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
			b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(tt.file)))
			if err != nil {
				t.Fatal(err)
			}
			if l := strings.Split(string(b), "\n")[got.Line-1]; strings.TrimSpace(l) != tt.text {
				t.Errorf("line %d is %q, want %q", got.Line, l, tt.text)
			}
		})
	}
}

// 引用符つきのバージョン、引用符つきで「:」を含む名前、行末の注釈、refPaths の中の version を読み分ける。
func TestReadVariants(t *testing.T) {
	yaml := `dependencies:
  - name: "quoted"
    version: "v0.5.4"
  - name: "registry.k8s.io/pause: dependents"
    version: 3.10.2 # note
    refPaths:
    - path: a
      version: 9.9.9
  - name: nover
    refPaths:
    - path: b
      version: 8.8.8
`
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "build", "dependencies.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, version string
		line          int
	}{
		{"quoted", "v0.5.4", 3},
		{"registry.k8s.io/pause: dependents", "3.10.2", 5},
	}
	for _, tt := range tests {
		got, err := kubernetes.New(kubernetes.Files).Read(context.Background(), dir, tt.name)
		if err != nil {
			t.Fatal(err)
		}
		if got.Version != tt.version || got.Line != tt.line {
			t.Errorf("%s: got %+v, want version %s line %d", tt.name, got, tt.version, tt.line)
		}
	}
	if _, err := kubernetes.New(kubernetes.Files).Read(context.Background(), dir, "nover"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("item without version: err = %v, want ErrNotFound", err)
	}
}

// hack/lib/etcd.sh から読めるのは etcd だけ。ほかの依存は、見つからないとする。
func TestReadFromEtcdScriptOnlyEtcd(t *testing.T) {
	if _, err := kubernetes.New(kubernetes.Files).Read(context.Background(), testdataDir(t, "v1.15.0"), "coredns-host"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// build/dependencies.yaml に etcd の項目がなくても、hack/lib/etcd.sh にあれば読む。
func TestReadFallsBackWhenTheItemIsMissing(t *testing.T) {
	dir := t.TempDir()
	for file, content := range map[string]string{
		"build/dependencies.yaml": "dependencies:\n  - name: other\n    version: 1.0.0\n",
		"hack/lib/etcd.sh":        "ETCD_VERSION=${ETCD_VERSION:-3.3.15}\n",
	} {
		path := filepath.Join(dir, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := domain.DependencyVersion{Name: "etcd", Version: "3.3.15", File: "hack/lib/etcd.sh", Line: 1}
	if got, err := kubernetes.New(kubernetes.Files).Read(context.Background(), dir, "etcd"); err != nil || got != want {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
}

// ReadFiles は、ディレクトリに取り出していないソースコードから、Read と同じく読む。ファイルがなければ次のファイルを読み、
// 読めなければエラーにする。
func TestReadFiles(t *testing.T) {
	files := map[string]string{"hack/lib/etcd.sh": "ETCD_VERSION=${ETCD_VERSION:-3.4.13}\n"}
	read := func(path string) ([]byte, error) {
		if s, ok := files[path]; ok {
			return []byte(s), nil
		}
		return nil, fmt.Errorf("%s: %w", path, domain.ErrNotFound)
	}
	want := domain.DependencyVersion{Name: "etcd", Version: "3.4.13", File: "hack/lib/etcd.sh", Line: 1}
	if got, err := kubernetes.New(kubernetes.Files).ReadFiles(read, "etcd"); err != nil || got != want {
		t.Errorf("ReadFiles = %+v, %v, want %+v", got, err, want)
	}
	broken := errors.New("the clone is broken")
	if _, err := kubernetes.New(kubernetes.Files).ReadFiles(func(string) ([]byte, error) { return nil, broken }, "etcd"); !errors.Is(err, broken) {
		t.Errorf("ReadFiles = %v, want %v", err, broken)
	}
}
