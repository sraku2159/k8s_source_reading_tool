package gitgrep_test

import (
	"errors"
	"os"
	"reflect"
	"slices"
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

// v1.9 以前の kube-scheduler は plugin/cmd にある。ほかの場所の同じ名前の起動オプションより前に並べ、ほかのコンポーネントでは後ろに並べる。
// サンプルのプログラムも後ろに並べる。
func TestDefinitionsOfPluginCommands(t *testing.T) {
	const (
		scheduler = "plugin/cmd/kube-scheduler/app/options/options.go"
		other     = "pkg/options/options.go"
		body      = "package x\n\nfunc f() { fs.Int32Var(&x, \"port\", 0, \"\") }\n"
	)
	r := gitrepotest.New(t)
	src := domain.ResolvedSource{Commit: r.Commit("add flags", map[string]string{scheduler: body, other: body, "examples/explorer/explorer.go": body}), WorkTree: r.Dir}
	for component, want := range map[domain.ComponentName][]string{
		"kube-scheduler": {scheduler, other, "examples/explorer/explorer.go"},
		"kube-proxy":     {other, "examples/explorer/explorer.go", scheduler},
	} {
		if got := definitionFiles(t, gitgrep.New(t.TempDir()), component, src, "port"); !slices.Equal(got, want) {
			t.Errorf("Definitions(%s) = %q, want %q", component, got, want)
		}
	}
	// 外の定義で順を変えると、次に探すときから効く。
	places := gitgrep.BuiltinPlaces()
	s := gitgrep.NewFrom(t.TempDir(), func() gitgrep.Places { return places })
	places = gitgrep.Places{CommandDirs: []string{"examples/{component}"}}
	if got, want := definitionFiles(t, s, "explorer", src, "port"), []string{"examples/explorer/explorer.go", other, scheduler}; !slices.Equal(got, want) {
		t.Errorf("Definitions with other places = %q, want %q", got, want)
	}
}

func definitionFiles(t *testing.T, s gitgrep.Source, component domain.ComponentName, src domain.ResolvedSource, name string) []string {
	t.Helper()
	got, err := s.Definitions(t.Context(), component, src, name)
	if err != nil {
		t.Fatal(err)
	}
	files := make([]string, len(got))
	for i, p := range got {
		files[i] = p.File
	}
	return files
}

func TestLoadPlaces(t *testing.T) {
	want := gitgrep.Places{
		CommandDirs: []string{"cmd/{component}", "plugin/cmd/{component}"},
		LaterDirs:   []string{"cmd", "plugin/cmd", "test", "hack", "examples", "federation"},
	}
	if got := gitgrep.BuiltinPlaces(); !reflect.DeepEqual(got, want) {
		t.Errorf("BuiltinPlaces = %+v, want %+v", got, want)
	}
	for name, c := range map[string]struct{ yaml, want string }{
		"no command":     {"laterDirs: [cmd]\n", "commandDirs is required"},
		"no placeholder": {"commandDirs: [cmd]\n", "has no {component}"},
		"outside":        {"commandDirs: ['../{component}']\n", "not a clean path"},
		"trailing slash": {"commandDirs: ['cmd/{component}']\nlaterDirs: [test/]\n", "not a clean path"},
		"unknown field":  {"commandDirs: ['cmd/{component}']\nscript: x\n", "script"},
	} {
		if _, err := gitgrep.LoadPlaces([]byte(c.yaml)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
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
