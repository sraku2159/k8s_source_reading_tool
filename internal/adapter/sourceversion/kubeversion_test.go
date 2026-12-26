package sourceversion_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceversion"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	baseGoFile = "staging/src/k8s.io/component-base/version/base.go"
	// oldBaseGoFile は、v1.16 以前の Kubernetes が、ビルドのときにバージョンを入れる変数を置くファイル。
	oldBaseGoFile = "pkg/version/base.go"
)

func TestKubeVersion(t *testing.T) {
	// v1.36.0 の base.go の該当する行。
	base136 := "var (\n\t// DefaultKubeBinaryVersion is the hard coded k8 binary version based on the latest K8s release.\n" +
		"\t// It is supposed to be consistent with gitMajor and gitMinor, except for local tests, where gitMajor and gitMinor are \"\".\n" +
		"\t// Should update for each minor release!\n\tDefaultKubeBinaryVersion = \"1.36\"\n)\n"
	for _, tc := range []struct {
		name  string
		files map[string]string
		dirs  map[string][]domain.DirEntry
		want  domain.KubeVersion // ゼロ値なら ErrNotFound
	}{
		{
			name:  "v1.36.0: the constant comes before the changelog",
			files: map[string]string{baseGoFile: base136},
			dirs:  map[string][]domain.DirEntry{"CHANGELOG": {{Name: "CHANGELOG-1.35.md"}}},
			want:  domain.KubeVersion{Major: 1, Minor: 36},
		},
		{
			name:  "v1.30.0: no constant, the newest file in CHANGELOG",
			files: map[string]string{baseGoFile: "package version\n"},
			dirs: map[string][]domain.DirEntry{
				"":          {{Name: "CHANGELOG", Dir: true}, {Name: "CHANGELOG.md"}},
				"CHANGELOG": {{Name: "CHANGELOG-1.2.md"}, {Name: "CHANGELOG-1.30.md"}, {Name: "CHANGELOG-1.9.md"}, {Name: "README.md"}},
			},
			want: domain.KubeVersion{Major: 1, Minor: 30},
		},
		{
			name: "v1.17.0: the changelog is in the root",
			dirs: map[string][]domain.DirEntry{"": {{Name: "CHANGELOG-1.17.md"}, {Name: "CHANGELOG.md"}, {Name: "cmd", Dir: true}}},
			want: domain.KubeVersion{Major: 1, Minor: 17},
		},
		{
			name:  "v1.6.0: no changelog, the version is in gitVersion",
			files: map[string]string{oldBaseGoFile: "var (\n\tgitMajor string = \"1\"\n\tgitMinor string = \"6\"\n\tgitVersion   string = \"v1.6.0+$Format:%h$\"\n)\n"},
			dirs:  map[string][]domain.DirEntry{"": {{Name: "CHANGELOG.md"}}},
			want:  domain.KubeVersion{Major: 1, Minor: 6},
		},
		{
			name:  "v1.8.0: only old changelogs are in the root",
			files: map[string]string{oldBaseGoFile: "\tgitVersion   string = \"v1.8.0+$Format:%h$\"\n"},
			dirs:  map[string][]domain.DirEntry{"": {{Name: "CHANGELOG-1.2.md"}, {Name: "CHANGELOG-1.6.md"}, {Name: "CHANGELOG.md"}}},
			want:  domain.KubeVersion{Major: 1, Minor: 8},
		},
		{
			name:  "v1.8.15: gitVersion is a placeholder, and the changelog of 1.8 exists",
			files: map[string]string{oldBaseGoFile: "\tgitVersion   = \"v0.0.0-master+$Format:%h$\"\n"},
			dirs:  map[string][]domain.DirEntry{"": {{Name: "CHANGELOG-1.6.md"}, {Name: "CHANGELOG-1.8.md"}}},
			want:  domain.KubeVersion{Major: 1, Minor: 8},
		},
		{
			name:  "v1.9.0: gitVersion is a placeholder",
			files: map[string]string{oldBaseGoFile: "\tgitVersion   = \"v0.0.0-master+$Format:%h$\"\n"},
			dirs:  map[string][]domain.DirEntry{"": {{Name: "CHANGELOG-1.8.md"}, {Name: "CHANGELOG-1.9.md"}}},
			want:  domain.KubeVersion{Major: 1, Minor: 9},
		},
		{
			name:  "a constant of another form falls back to the changelog",
			files: map[string]string{baseGoFile: "\tDefaultKubeBinaryVersion = \"1.36.0\"\n"},
			dirs:  map[string][]domain.DirEntry{"CHANGELOG": {{Name: "CHANGELOG-1.36.md"}}},
			want:  domain.KubeVersion{Major: 1, Minor: 36},
		},
		{
			name:  "a constant in a comment is not read",
			files: map[string]string{baseGoFile: "// DefaultKubeBinaryVersion = \"1.36\" in a comment\n"},
		},
		{
			name: "etcd",
			dirs: map[string][]domain.DirEntry{"": {{Name: "CHANGELOG", Dir: true}}, "CHANGELOG": {{Name: "CHANGELOG-3.6.md"}, {Name: "CHANGELOG-4.0.md"}}},
		},
		{
			name: "a directory with the name of a changelog",
			dirs: map[string][]domain.DirEntry{"": {{Name: "CHANGELOG-1.17.md", Dir: true}}},
		},
		{name: "nothing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := sourceversion.KubeVersionRules().Read(
				func(path string) ([]byte, error) {
					if s, ok := tc.files[path]; ok {
						return []byte(s), nil
					}
					return nil, fmt.Errorf("file %q: %w", path, domain.ErrNotFound)
				},
				func(dir string) ([]domain.DirEntry, error) {
					if es, ok := tc.dirs[dir]; ok {
						return es, nil
					}
					return nil, fmt.Errorf("directory %q: %w", dir, domain.ErrNotFound)
				},
			)
			if got != tc.want {
				t.Errorf("Read = %v, want %v", got, tc.want)
			}
			if wantErr := tc.want == (domain.KubeVersion{}); wantErr != errors.Is(err, domain.ErrNotFound) || !wantErr && err != nil {
				t.Errorf("Read error = %v, want ErrNotFound %v", err, wantErr)
			}
		})
	}
}

// 見つからない以外のエラーは、次の読み方に進まずに返す。
func TestKubeVersionError(t *testing.T) {
	broken := errors.New("broken repository")
	list := func(string) ([]domain.DirEntry, error) { return []domain.DirEntry{{Name: "CHANGELOG-1.30.md"}}, nil }
	if _, err := sourceversion.KubeVersionRules().Read(func(string) ([]byte, error) { return nil, broken }, list); !errors.Is(err, broken) {
		t.Errorf("Read with a failing readFile: %v, want %v", err, broken)
	}
}
