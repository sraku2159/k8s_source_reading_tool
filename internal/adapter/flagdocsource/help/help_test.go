package help_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdocsource/help"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// kubeHelp は、v1.36.0 の Kubernetes のコンポーネントの --help の実機の出力（実験 #8 で保存したもの）。
const kubeHelp = "../../../../experiments/doc-translation/testdata/help/"

// etcdHelp は、etcd v3.6.0 の server/etcdmain/help.go の flagsline を、実行時に決まる値（デフォルト値と
// feature gate の一覧）を埋めて組み立てた --help の出力。
const etcdHelp = "testdata/etcd.txt"

// kubeProxyHelp は、kube-proxy v1.36.0 の --help の形（cobra のデフォルトのテンプレート。見出しは "Flags:" だけ）を、
// v1.36.0 の vendor と同じ cobra v1.10.2 と pflag v1.0.9 で出力したもの。説明（Long）と、フラグの一部の定義
// （cmd/kube-proxy/app/options.go の AddFlags から、型の違うものと、改行を含む説明、デフォルト値、短い名前、
// 非推奨で隠れるもの）を写した。
const kubeProxyHelp = "testdata/kube-proxy.txt"

const (
	envHelpFile = "KAIDOKU_TEST_HELP_FILE"
	envHelpExit = "KAIDOKU_TEST_HELP_EXIT"
)

// TestMain は、envHelpFile があれば、このテストのバイナリを「--help に envHelpFile を出すコンポーネント」として
// 動かす。テストでは、計画のバイナリをこのテストのバイナリにする。
func TestMain(m *testing.M) {
	if path := os.Getenv(envHelpFile); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		os.Stdout.Write(b)
		code, _ := strconv.Atoi(os.Getenv(envHelpExit))
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// selfPlanner は、計画のバイナリをこのテストのバイナリにし、--help に file を出させる。
func selfPlanner(t *testing.T, file string, exit int) help.Planner {
	t.Helper()
	abs, err := filepath.Abs(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(envHelpFile, abs)
	t.Setenv(envHelpExit, strconv.Itoa(exit))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return help.PlannerFunc(func(context.Context, domain.ComponentName, domain.ResolvedSource) (domain.BuildPlan, error) {
		return domain.BuildPlan{Binary: self}, nil
	})
}

func newSource(t *testing.T, p help.Planner) help.Source {
	t.Helper()
	s, err := help.New(p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContract(t *testing.T) {
	for _, c := range []struct {
		component domain.ComponentName
		file      string
	}{
		{"kube-apiserver", kubeHelp + "kube-apiserver.txt"},
		{"kube-scheduler", kubeHelp + "kube-scheduler.txt"},
		{"kube-proxy", kubeProxyHelp},
		{"etcd", etcdHelp},
	} {
		t.Run(string(c.component), func(t *testing.T) {
			contract.RunFlagDocSource(t, func(t *testing.T) contract.FlagDocSourceFixture {
				return contract.FlagDocSourceFixture{
					Source:    newSource(t, selfPlanner(t, c.file, 0)),
					Component: c.component,
					Resolved:  domain.ResolvedSource{Commit: "c0ffee"},
				}
			})
		})
	}
}

func parseFile(t *testing.T, file string) map[string]domain.FlagDoc {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	flags, err := help.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]domain.FlagDoc{}
	for _, f := range flags {
		out[f.Name] = f
	}
	if len(out) != len(flags) {
		t.Errorf("Parse returned duplicated names")
	}
	return out
}

func TestParseKubernetes(t *testing.T) {
	// 数は docs/experiments/0007-doc-translation.md の「実機の --help から取り出した説明文」の表と同じ。
	for file, want := range map[string]int{"kube-apiserver.txt": 172, "kube-controller-manager.txt": 148, "kube-scheduler.txt": 62} {
		if got := len(parseFile(t, kubeHelp+file)); got != want {
			t.Errorf("%s: %d flags, want %d", file, got, want)
		}
	}
	flags := parseFile(t, kubeHelp+"kube-apiserver.txt")
	for _, want := range []domain.FlagDoc{
		{Name: "secure-port", Type: "int", Default: "6443", Section: "Secure serving",
			Description: "The port on which to serve HTTPS with authentication and authorization. It cannot be switched off with 0."},
		{Name: "storage-backend", Type: "string", Section: "Etcd",
			Description: "The storage backend for persistence. Options: 'etcd3' (default)."},
		{Name: "enable-logs-handler", Section: "Generic",
			Description: "If true, install a /logs handler for the apiserver logs. (DEPRECATED: Log handler functionality is deprecated)"},
		{Name: "help", Section: "Global", Description: "help for kube-apiserver"},
	} {
		got := flags[want.Name]
		if want.Name == "enable-logs-handler" {
			want.Section = got.Section // セクションは確かめない
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("--%s =\n%+v\nwant\n%+v", want.Name, got, want)
		}
	}
}

func TestParseCobraDefault(t *testing.T) {
	flags := parseFile(t, kubeProxyHelp)
	if got, want := len(flags), 9; got != want {
		t.Errorf("%d flags, want %d", got, want)
	}
	if _, ok := flags["healthz-port"]; ok {
		t.Error("--healthz-port is deprecated and hidden, but Parse returned it")
	}
	for _, want := range []domain.FlagDoc{
		{Name: "cleanup", Section: "Flags", Description: "If true cleanup iptables and ipvs rules and exit."},
		{Name: "kube-api-burst", Type: "int32", Default: "10", Section: "Flags",
			Description: "Burst to use while talking with kubernetes apiserver"},
		{Name: "iptables-sync-period", Type: "duration", Default: "30s", Section: "Flags",
			Description: "An interval (e.g. '5s', '1m', '2h22m') indicating how frequently various re-synchronizing and cleanup operations are performed. Must be greater than 0."},
		{Name: "feature-gates", Type: "mapStringBool", Section: "Flags",
			Description: "A set of key=value pairs that describe feature gates for alpha/experimental features. Options are:\n" +
				"APIResponseCompression=true|false (BETA - default=true)\n" +
				"AllAlpha=true|false (ALPHA - default=false)\n" +
				"AllBeta=true|false (BETA - default=false)\n" +
				"This parameter is ignored if a config file is specified by --config."},
		{Name: "help", Section: "Flags", Description: "help for kube-proxy"},
		{Name: "v", Type: "Level", Section: "Flags", Description: "number for the log level verbosity"},
	} {
		if got := flags[want.Name]; !reflect.DeepEqual(got, want) {
			t.Errorf("--%s =\n%+v\nwant\n%+v", want.Name, got, want)
		}
	}
}

func TestParseCobraGlobalFlags(t *testing.T) {
	// サブコマンドの --help は、親のフラグを "Global Flags:" に出す。
	const out = "Usage:\n  cmd sub [flags]\n\nFlags:\n  -h, --help   help for sub\n\nGlobal Flags:\n      --kubeconfig string   Path to the kubeconfig file\n"
	flags, err := help.Parse([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.FlagDoc{
		{Name: "help", Section: "Flags", Description: "help for sub"},
		{Name: "kubeconfig", Type: "string", Section: "Global Flags", Description: "Path to the kubeconfig file"},
	}
	if !reflect.DeepEqual(flags, want) {
		t.Errorf("Parse =\n%+v\nwant\n%+v", flags, want)
	}
}

func TestParseEtcd(t *testing.T) {
	flags := parseFile(t, etcdHelp)
	if len(flags) < 100 {
		t.Errorf("%d flags, want at least 100", len(flags))
	}
	for _, want := range []domain.FlagDoc{
		{Name: "name", Default: "default", Section: "Member", Description: "Human-readable name for this member."},
		{Name: "bcrypt-cost", Default: "10", Section: "Auth",
			Description: "Specify the cost / strength of the bcrypt algorithm for hashing auth passwords. Valid values are between 4 and 31."},
		{Name: "unsafe-no-fsync", Default: "false", Section: "Unsafe feature", Description: "Disables fsync, unsafe, will cause data loss."},
	} {
		if got := flags[want.Name]; !reflect.DeepEqual(got, want) {
			t.Errorf("--%s =\n%+v\nwant\n%+v", want.Name, got, want)
		}
	}
	gates := flags["feature-gates"]
	if gates.Default != "" || gates.Section != "Member" {
		t.Errorf("--feature-gates = %+v", gates)
	}
	const tail = "\nTxnModeWriteWithSharedBuffer=true|false (BETA - default=true)"
	if len(gates.Description) < len(tail) || gates.Description[len(gates.Description)-len(tail):] != tail {
		t.Errorf("--feature-gates description does not end with the gate list: %q", gates.Description)
	}
}

func TestFlagsNonZeroExit(t *testing.T) {
	flags, err := newSource(t, selfPlanner(t, etcdHelp, 2)).Flags(t.Context(), "etcd", domain.ResolvedSource{})
	if err != nil || len(flags) == 0 {
		t.Errorf("Flags with a non-zero exit but a help output = %d flags, %v", len(flags), err)
	}
}

func TestFlagsErrors(t *testing.T) {
	plan := func(binary string, err error) help.Planner {
		return help.PlannerFunc(func(context.Context, domain.ComponentName, domain.ResolvedSource) (domain.BuildPlan, error) {
			return domain.BuildPlan{Binary: binary}, err
		})
	}
	ctx := t.Context()
	for name, c := range map[string]struct {
		planner help.Planner
		want    error
	}{
		"not built":     {plan(filepath.Join(t.TempDir(), "kube-apiserver"), nil), domain.ErrNotReady},
		"relative path": {plan("_output/bin/kube-apiserver", nil), domain.ErrInvalidPath},
		"plan fails":    {plan("", domain.ErrNotFound), domain.ErrNotFound},
	} {
		if _, err := newSource(t, c.planner).Flags(ctx, "kube-apiserver", domain.ResolvedSource{}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if _, err := newSource(t, plan("/x", nil)).Flags(ctx, "", domain.ResolvedSource{}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("empty component: %v", err)
	}
	if _, err := help.New(nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New(nil): %v", err)
	}
	empty := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newSource(t, selfPlanner(t, empty, 0)).Flags(ctx, "etcd", domain.ResolvedSource{}); err == nil {
		t.Error("Flags with an empty --help returned no error")
	}
	if _, err := help.Parse([]byte("Generic flags:\n\n      --a string   x\nnot indented\n")); err == nil {
		t.Error("Parse of a broken continuation line returned no error")
	}
}
