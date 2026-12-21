package gitgrep_test

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdefinitionsource/gitgrep"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepotest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestMain(m *testing.M) {
	gitrepotest.IsolateGlobalConfig()
	os.Exit(m.Run())
}

const kubeletOptions = `package options

const flagMaxPods = "max-pods"

func (c *KubeletFlags) AddFlags(fs *pflag.FlagSet) {
	fs.Int32Var(&c.MaxPods, "max-pods", c.MaxPods, "Number of Pods that can run on this Kubelet.")
	fs.MarkDeprecated("max-pods", "use the config file")
}
`

// newRepo は、kubelet の起動オプションを定義した小さなリポジトリの作業ツリーと、そのコミットを返す。
func newRepo(t *testing.T) domain.ResolvedSource {
	t.Helper()
	r := gitrepotest.New(t)
	commit := r.Commit("add flags", map[string]string{
		"cmd/kubelet/app/options/options.go":      kubeletOptions,
		"pkg/other/other.go":                      "package other\n\nfunc f(fs *pflag.FlagSet) { fs.Int32Var(&x, \"max-pods\", 0, \"\") }\n",
		"cmd/kubelet/app/options/options_test.go": "package options\n\nvar _ = \"max-pods\"\n",
		"vendor/k8s.io/x/x.go":                    "package x\n\nvar _ = \"max-pods\"\n",
	})
	// コミットしていない変更は探さない（SourceBrowser と同じく、Commit の中身を読む）。
	if err := os.WriteFile(r.Dir+"/pkg/other/new.go", []byte("package other\n\nvar _ = \"max-pods\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return domain.ResolvedSource{Commit: commit, WorkTree: r.Dir}
}

func TestContract(t *testing.T) {
	contract.RunFlagDefinitionSource(t, func(t *testing.T) contract.FlagDefinitionSourceFixture {
		return contract.FlagDefinitionSourceFixture{Source: gitgrep.New(t.TempDir()), Component: "kubelet", Resolved: newRepo(t), Known: "max-pods"}
	})
}

// フラグを定義する関数に渡した行を先に、その中ではコンポーネントのコマンドのディレクトリを先にする。vendor とテストは探さない。
func TestDefinitionsOrder(t *testing.T) {
	src := newRepo(t)
	got, err := gitgrep.New(t.TempDir()).Definitions(t.Context(), "kubelet", src, "max-pods")
	if err != nil {
		t.Fatal(err)
	}
	const opts = "cmd/kubelet/app/options/options.go"
	want := []domain.Position{
		{File: opts, Line: 6, Column: 26},
		{File: "pkg/other/other.go", Line: 3, Column: 45},
		{File: opts, Line: 3, Column: 21},
		{File: opts, Line: 7, Column: 20},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Definitions = %+v, want %+v", got, want)
	}
}

func TestDefinitionsOfOddNames(t *testing.T) {
	src := newRepo(t)
	for _, name := range []string{`max-pods" -e "x`, "-e", "a b"} {
		got, err := gitgrep.New(t.TempDir()).Definitions(t.Context(), "kubelet", src, name)
		if err != nil || len(got) != 0 {
			t.Errorf("Definitions(%q) = %+v, %v, want none", name, got, err)
		}
	}
}

func TestDefinitionsErrors(t *testing.T) {
	s := gitgrep.New(t.TempDir())
	if _, err := s.Definitions(t.Context(), "kubelet", domain.ResolvedSource{Commit: "main"}, "max-pods"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Definitions with a short commit: %v, want ErrInvalidArgument", err)
	}
	missing := domain.ResolvedSource{Commit: strings.Repeat("1", 40), WorkTree: t.TempDir()}
	if _, err := s.Definitions(t.Context(), "kubelet", missing, "max-pods"); err == nil {
		t.Error("Definitions in a directory that is not a repository returned no error")
	}
}
