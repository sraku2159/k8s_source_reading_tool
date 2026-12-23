package usecase

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 偽の実装を組み合わせたユースケースのテストは internal/usecasetest にある。
// ここでは、port の実装に頼らない部分だけを確かめる。

func TestNewClusterRejectsIncompleteConfig(t *testing.T) {
	_, err := NewCluster(ClusterConfig{WorkDir: "/tmp/kaidoku"})
	if err == nil {
		t.Fatal("NewCluster accepted a config without ports")
	}
	for _, name := range []string{"Fetcher", "Catalog", "SourceCatalog", "Builds", "Processes", "Data", "DataVersions", "Events", "Builders", "GoVersions"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name the missing %s", err, name)
		}
	}
	if _, err := NewProvisioner(ProvisionerConfig{}); err == nil {
		t.Error("NewProvisioner accepted a config without Environments")
	}
}

func TestSourceDirStaysInsideWorkDir(t *testing.T) {
	c := &Cluster{workDir: "/work"}
	got, err := c.sourceDir("etcd", "0123abcd")
	if err != nil || got != filepath.Join("/work", "source", "etcd", "0123abcd") {
		t.Errorf("sourceDir = %q, %v", got, err)
	}
	for _, bad := range []string{"", ".", "..", "../etc", "a/b", `a\b`, "a\x00b"} {
		if got, err := c.sourceDir("etcd", bad); err == nil {
			t.Errorf("sourceDir(etcd, %q) = %q, want an error", bad, got)
		}
		if got, err := c.sourceDir(domain.SourceName(bad), "0123abcd"); err == nil {
			t.Errorf("sourceDir(%q, 0123abcd) = %q, want an error", bad, got)
		}
	}
}

// readGoVersion は、渡された読み方で dir の表のファイルを読む。ないファイルは空とみなし、ほかの読み誤りは
// そのまま返す。
func TestReadGoVersion(t *testing.T) {
	const dir = "/work/source/etcd/0123abcd"
	errRead := errors.New("disk on fire")
	rules := domain.GoVersionRules{Files: domain.GoVersionFiles{{Path: ".go-version", Format: domain.GoVersionPlain}, {Path: "go.mod", Format: domain.GoVersionGoMod}}}
	files := func(m map[string]string, fail map[string]bool) func(string) ([]byte, error) {
		return func(name string) ([]byte, error) {
			rel, err := filepath.Rel(dir, name)
			if err != nil || !filepath.IsLocal(rel) {
				t.Errorf("read %q, want a file in %q", name, dir)
			}
			if fail[rel] {
				return nil, errRead
			}
			if v, ok := m[rel]; ok {
				return []byte(v), nil
			}
			return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
		}
	}
	tests := []struct {
		name    string
		files   map[string]string
		fail    map[string]bool
		want    string
		wantErr error
	}{
		{"go-version wins", map[string]string{".go-version": "1.24.13\n", "go.mod": "module x\n\ngo 1.23.0\n"}, nil, "1.24.13", nil},
		{"go.mod only", map[string]string{"go.mod": "module x\n\ngo 1.23.0\ntoolchain go1.24.2\n"}, nil, "1.24.2", nil},
		{"neither", nil, nil, "", nil},
		{"read error", map[string]string{"go.mod": "module x\n\ngo 1.23.0\n"}, map[string]bool{".go-version": true}, "", errRead},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readGoVersion(rules, files(tt.files, tt.fail), dir)
			switch {
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("got %+v, %v; want %v", got, err, tt.wantErr)
				}
			case tt.want == "":
				if err == nil {
					t.Errorf("got %+v, want an error (no version anywhere)", got)
				}
			case err != nil || got.Version != tt.want:
				t.Errorf("got %+v, %v; want %q", got, err, tt.want)
			}
		})
	}
}
