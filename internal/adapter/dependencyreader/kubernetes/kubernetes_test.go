package kubernetes_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/dependencyreader/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// testdata/<タグ>/build/dependencies.yaml は、kubernetes/kubernetes のそのタグの build/dependencies.yaml を
// そのまま取ったもの（https://raw.githubusercontent.com/kubernetes/kubernetes/<タグ>/build/dependencies.yaml）。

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
			Reader:      kubernetes.Reader{},
			Dir:         testdataDir(t, "v1.36.0"),
			Name:        "etcd",
			Version:     "3.6.8",
			MissingName: "no-such-dependency",
		}
	})
}

func TestReadEtcd(t *testing.T) {
	tests := []struct {
		tag, version string
		line         int
	}{
		{"v1.36.0", "3.6.8", 67},
		{"v1.37.0", "3.7.0", 67},
	}
	for _, tt := range tests {
		t.Run(tt.tag, func(t *testing.T) {
			dir := testdataDir(t, tt.tag)
			got, err := kubernetes.Reader{}.Read(context.Background(), dir, "etcd")
			if err != nil {
				t.Fatal(err)
			}
			want := domain.DependencyVersion{Name: "etcd", Version: tt.version, File: "build/dependencies.yaml", Line: tt.line}
			if got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
			b, err := os.ReadFile(filepath.Join(dir, "build", "dependencies.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if l := strings.Split(string(b), "\n")[got.Line-1]; strings.TrimSpace(l) != "version: "+tt.version {
				t.Errorf("line %d is %q, want the version line", got.Line, l)
			}
		})
	}
}

// 引用符つきの版、引用符つきで「:」を含む名前、行末の注釈、refPaths の中の version を読み分ける。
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
		got, err := kubernetes.Reader{}.Read(context.Background(), dir, tt.name)
		if err != nil {
			t.Fatal(err)
		}
		if got.Version != tt.version || got.Line != tt.line {
			t.Errorf("%s: got %+v, want version %s line %d", tt.name, got, tt.version, tt.line)
		}
	}
	if _, err := (kubernetes.Reader{}).Read(context.Background(), dir, "nover"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("item without version: err = %v, want ErrNotFound", err)
	}
}
