package flagprobe_test

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/flagprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdocsource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// styleEnv が空でなければ、このテストのバイナリは、その読み方で起動オプションを読むコンポーネントの代わりをする。
const styleEnv = "KAIDOKU_FLAGPROBE_STYLE"

// needEnv が unset なら、起動オプションを読む前に終わる。
const needEnv = "KAIDOKU_FLAGPROBE_NEED"

func TestMain(m *testing.M) {
	if os.Getenv(needEnv) == "unset" {
		fmt.Println("needs an environment variable")
		os.Exit(1)
	}
	switch style := os.Getenv(styleEnv); style {
	case "":
		os.Exit(m.Run())
	case "kubernetes":
		likeKubernetes()
	case "etcd":
		likeEtcd()
	case "crash":
		fmt.Fprintln(os.Stderr, "cannot load a library")
		os.Exit(127)
	}
	// 起動オプションを読み終えて動き出した。--help を付けて実行する限り、ここには来ない。
	fmt.Println("started")
	os.Exit(3)
}

// likeKubernetes は、pflag で読む。--hidden は、非推奨で --help に出ない。
func likeKubernetes() {
	fs := pflag.NewFlagSet("component", pflag.ExitOnError)
	fs.Int("secure-port", 6443, "the port")
	fs.String("issuer", "", "the issuer")
	fs.Int("hidden", 0, "an old port")
	_ = fs.MarkDeprecated("hidden", "it is going away")
	_ = fs.Parse(os.Args[1:])
}

// likeEtcd は、標準ライブラリの flag で読む。
func likeEtcd() {
	fs := flag.NewFlagSet("etcd", flag.ExitOnError)
	fs.Int("secure-port", 6443, "the port")
	fs.String("issuer", "", "the issuer")
	fs.Int("hidden", 0, "an old port")
	_ = fs.Parse(os.Args[1:])
}

func accepted(name string) domain.FactKey {
	return domain.NewFactKey(domain.FactFlagAccepted, "--"+name)
}

// newSource は、--help に secure-port だけが出るコンポーネントを調べる Source を返す。
func newSource(t *testing.T, style string) flagprobe.Source {
	t.Helper()
	return newSourceWithEnviron(t, style, nil)
}

func newSourceWithEnviron(t *testing.T, style string, environ flagprobe.Environ) flagprobe.Source {
	t.Helper()
	t.Setenv(styleEnv, style)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	flags := fake.New()
	flags.Add("component", domain.FlagDoc{Name: "secure-port"})
	s, err := flagprobe.New(flags, func(context.Context, domain.FactTarget) (string, error) { return self, nil }, environ)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContract(t *testing.T) {
	for _, style := range []string{"kubernetes", "etcd"} {
		t.Run(style, func(t *testing.T) {
			contract.RunFactSource(t, func(t *testing.T) contract.FactSourceFixture {
				return contract.FactSourceFixture{
					Source: newSource(t, style),
					Target: domain.FactTarget{Component: "component"},
					// hidden は数なので、空の値は正しくない。それでも、知っている起動オプションだと分かる。
					Present: map[domain.FactKey]string{accepted("secure-port"): "", accepted("issuer"): "", accepted("hidden"): ""},
					// issuer-of は、知っている issuer で始まる別の名前。
					Absent: []domain.FactKey{accepted("gone"), accepted("issuer-of")},
				}
			})
		})
	}
}

// 起動オプションを読む前に落ちたら、受け取るかは分からない。
func TestUnreadableAnswer(t *testing.T) {
	facts, err := newSource(t, "crash").Facts(t.Context(), domain.FactTarget{Component: "component"}, []domain.FactKey{accepted("issuer"), accepted("a=b")})
	if err != nil {
		t.Fatal(err)
	}
	if state, reason := facts.State(accepted("issuer")); state != domain.FactUnknown || !strings.Contains(reason, "cannot load a library") {
		t.Errorf("issuer: %s %q, want unknown with the first line of the output", state, reason)
	}
	if cause := facts.UnknownCause(accepted("issuer")); cause != domain.UnknownUnreadableAnswer {
		t.Errorf("cause of issuer = %q, want %q", cause, domain.UnknownUnreadableAnswer)
	}
	if state, _ := facts.State(accepted("a=b")); state != domain.FactUnknown {
		t.Errorf("a name with a value is %s, want unknown", state)
	}
}

// 定義の環境変数を足して実行する。環境変数が決まらなければ、調べずにエラーを返す。
func TestEnviron(t *testing.T) {
	t.Setenv(needEnv, "unset")
	target := domain.FactTarget{Component: "component"}
	broken := errors.New("cannot decide the environment")
	for name, c := range map[string]struct {
		environ flagprobe.Environ
		want    domain.FactState
		err     error
	}{
		"without it": {want: domain.FactUnknown},
		"with it": {want: domain.FactPresent, environ: func(_ context.Context, got domain.FactTarget) ([]string, error) {
			if got.Component != target.Component {
				t.Errorf("asked for the environment of %q", got.Component)
			}
			return []string{needEnv + "=set"}, nil
		}},
		"undecided": {err: broken, environ: func(context.Context, domain.FactTarget) ([]string, error) { return nil, broken }},
	} {
		facts, err := newSourceWithEnviron(t, "etcd", c.environ).Facts(t.Context(), target, []domain.FactKey{accepted("issuer")})
		if !errors.Is(err, c.err) {
			t.Errorf("%s: Facts = %v, want %v", name, err, c.err)
		}
		if err != nil {
			continue
		}
		if got, reason := facts.State(accepted("issuer")); got != c.want {
			t.Errorf("%s: issuer is %s (%s), want %s", name, got, reason, c.want)
		}
	}
}

func TestErrors(t *testing.T) {
	if _, err := flagprobe.New(nil, nil, nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New(nil, nil) = %v, want ErrInvalidArgument", err)
	}
	missing := filepath.Join(t.TempDir(), "component")
	s, err := flagprobe.New(fake.New(), func(context.Context, domain.FactTarget) (string, error) { return missing, nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	var unknown *domain.UnknownError
	if _, err := s.Facts(t.Context(), domain.FactTarget{Component: "component"}, []domain.FactKey{accepted("v")}); !errors.Is(err, domain.ErrNotReady) || !errors.As(err, &unknown) || unknown.Cause != domain.UnknownNotBuilt {
		t.Errorf("Facts before the build = %v, want ErrNotReady with the cause %q", err, domain.UnknownNotBuilt)
	} else if want := "flag probe: component is not built yet (" + missing + "): " + domain.ErrNotReady.Error(); err.Error() != want {
		t.Errorf("Facts before the build = %q, want %q", err, want)
	}
	// 実行できないファイル。
	if err := os.WriteFile(missing, []byte("not a program"), 0o600); err != nil {
		t.Fatal(err)
	}
	facts, err := s.Facts(t.Context(), domain.FactTarget{Component: "component"}, []domain.FactKey{accepted("v")})
	if err != nil {
		t.Fatal(err)
	}
	if cause := facts.UnknownCause(accepted("v")); cause != domain.UnknownNotRun {
		t.Errorf("cause for a file that cannot run = %q, want %q", cause, domain.UnknownNotRun)
	}
}
