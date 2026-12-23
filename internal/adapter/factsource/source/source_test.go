package source_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/source"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceversion"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// tree は、files（相対パスから中身へ）を置いたディレクトリを返す。
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// links は、足した事実の種類の読み方の例。
var links = source.Reader{Kind: "links", Read: func(tree fs.FS, key domain.FactKey) (string, bool, error) {
	_, glob := key.Split()
	names, err := fs.Glob(tree, glob)
	return strings.Join(names, " "), len(names) > 0, err
}}

func newSource(t *testing.T, dir string, err error) source.Source {
	t.Helper()
	s, newErr := source.New(func(context.Context, domain.FactTarget) (string, error) { return dir, err }, sourceversion.KubeVersionRules, links)
	if newErr != nil {
		t.Fatal(newErr)
	}
	return s
}

func TestFactSourceContract(t *testing.T) {
	contract.RunFactSource(t, func(t *testing.T) contract.FactSourceFixture {
		dir := tree(t, map[string]string{"go.mod": "module k8s.io/kubernetes\n", "server/main.go": "", "CHANGELOG/CHANGELOG-1.30.md": ""})
		return contract.FactSourceFixture{
			Source: newSource(t, dir, nil),
			Target: domain.FactTarget{Component: "kube-apiserver"},
			Present: map[domain.FactKey]string{
				"file:go.mod":          "module k8s.io/kubernetes\n",
				"file:server":          "",
				domain.FactKubeVersion: "1.30",
				"links:server/*":       "server/main.go",
			},
			Absent: []domain.FactKey{"file:server/go.mod", "file:go.mod/x", "links:vendor/*"},
		}
	})
}

func TestFactsOfOtherSources(t *testing.T) {
	outside := tree(t, map[string]string{"secret": "s"})
	dir := tree(t, map[string]string{"CHANGELOG/CHANGELOG-3.6.md": ""})
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	facts, err := newSource(t, dir, nil).Facts(t.Context(), domain.FactTarget{}, []domain.FactKey{domain.FactKubeVersion, "file:link", "file:../secret"})
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[domain.FactKey]domain.FactState{
		domain.FactKubeVersion: domain.FactAbsent, // etcd
		"file:link":            domain.FactUnknown,
		"file:../secret":       domain.FactUnknown,
	} {
		if state, detail := facts.State(k); state != want {
			t.Errorf("%s = %s %q, want %s", k, state, detail, want)
		}
	}
}

func TestFactsBeforeFetch(t *testing.T) {
	_, err := newSource(t, "", domain.ErrNotReady).Facts(t.Context(), domain.FactTarget{}, []domain.FactKey{"file:go.mod"})
	if !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("Facts = %v, want ErrNotReady", err)
	}
	if _, err := source.New(nil, sourceversion.KubeVersionRules); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New without locate = %v, want ErrInvalidArgument", err)
	}
	locate := func(context.Context, domain.FactTarget) (string, error) { return "", nil }
	if _, err := source.New(locate, nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New without kubeVersions = %v, want ErrInvalidArgument", err)
	}
}

// TestFileFacts は、コンポーネントの対象がなくても、ディレクトリからファイルの事実だけを読むことを確かめる。
func TestFileFacts(t *testing.T) {
	dir := tree(t, map[string]string{"plugin/cmd/x/main.go": ""})
	got, err := source.FileFacts(dir, []domain.FactKey{"file:plugin/cmd/x", "file:cmd/x", domain.FactKubeVersion})
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[domain.FactKey]domain.FactState{
		"file:plugin/cmd/x": domain.FactPresent, "file:cmd/x": domain.FactAbsent, domain.FactKubeVersion: domain.FactUnknown,
	} {
		if state, detail := got.State(key); state != want {
			t.Errorf("%s: %v (%s), want %v", key, state, detail, want)
		}
	}
	if _, err := source.FileFacts(filepath.Join(dir, "gone"), []domain.FactKey{"file:a"}); err == nil {
		t.Error("got no error for a directory that does not exist")
	}
}
