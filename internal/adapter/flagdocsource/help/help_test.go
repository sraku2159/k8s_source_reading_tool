package help_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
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
// 非推奨で隠れるもの）をコピーした。
const kubeProxyHelp = "testdata/kube-proxy.txt"

// 古いバージョンの --help。Kubernetes のものは、dl.k8s.io の公式のバイナリ（linux/amd64）を実行した実機の出力
// （v1.5.0 は標準エラーの出力で、1行目のバイナリのパスだけを書き換えた）。etcd v3.3.10 のものは、etcdmain/help.go の
// flagsline を、embed パッケージの定数（DefaultMaxSnapshots など）を埋めて組み立てたもの。
const (
	kubeAPIServer15  = "testdata/kube-apiserver-1.15.txt"
	kubeController15 = "testdata/kube-controller-manager-1.15.txt"
	kubeAPIServer5   = "testdata/kube-apiserver-1.5.txt"
	etcd33Help       = "testdata/etcd-3.3.txt"
)

const (
	envHelpFile   = "KAIDOKU_TEST_HELP_FILE"
	envHelpExit   = "KAIDOKU_TEST_HELP_EXIT"
	envHelpStderr = "KAIDOKU_TEST_HELP_STDERR"
	// envHelpNeed が unset なら、--help に答えずに終わる。
	envHelpNeed = "KAIDOKU_TEST_HELP_NEED"
	// envHelpKill があれば、--help の半分を出したところで、シグナルで終わる。
	envHelpKill = "KAIDOKU_TEST_HELP_KILL"
)

// TestMain は、envHelpFile があれば、このテストのバイナリを「--help に envHelpFile を出すコンポーネント」として
// 動かす。テストでは、計画のバイナリをこのテストのバイナリにする。envHelpStderr があれば、標準出力には envHelpStderr を、
// 標準エラーに envHelpFile を出す。
func TestMain(m *testing.M) {
	if path := os.Getenv(envHelpFile); path != "" {
		if os.Getenv(envHelpNeed) == "unset" {
			fmt.Println("needs an environment variable")
			os.Exit(1)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		if os.Getenv(envHelpKill) != "" {
			os.Stdout.Write(b[:len(b)/2])
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		}
		if first := os.Getenv(envHelpStderr); first != "" {
			fmt.Println(first)
			os.Stderr.Write(b)
		} else {
			os.Stdout.Write(b)
		}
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
	s, err := help.New(p, nil)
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
		{"kube-apiserver", kubeAPIServer15},
		{"kube-controller-manager", kubeController15},
		{"kube-apiserver", kubeAPIServer5},
		{"etcd", etcd33Help},
	} {
		t.Run(filepath.Base(c.file), func(t *testing.T) {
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

// 定義の環境変数を足して実行する。環境変数がなければ答えないバイナリでは、その答えの最初の行をエラーの文に出す。
func TestEnviron(t *testing.T) {
	planner := selfPlanner(t, etcdHelp, 0)
	t.Setenv(envHelpNeed, "unset")
	src := domain.ResolvedSource{Commit: "c0ffee"}
	broken := errors.New("cannot decide the environment")
	for name, c := range map[string]struct {
		environ help.Environ
		want    string
		cause   domain.UnknownCause
	}{
		"without it": {want: "needs an environment variable", cause: domain.UnknownUnreadableAnswer},
		"with it": {environ: func(_ context.Context, target domain.FactTarget) ([]string, error) {
			if target != (domain.FactTarget{Component: "etcd", Source: src}) {
				t.Errorf("asked for the environment of %+v", target)
			}
			return []string{envHelpNeed + "=set"}, nil
		}},
		"undecided": {want: broken.Error(), environ: func(context.Context, domain.FactTarget) ([]string, error) { return nil, broken }},
	} {
		s, err := help.New(planner, c.environ)
		if err != nil {
			t.Fatal(err)
		}
		flags, err := s.Flags(t.Context(), "etcd", src)
		if c.want == "" {
			if err != nil || len(flags) == 0 {
				t.Errorf("%s: Flags = %d flags, %v", name, len(flags), err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: Flags = %v, want an error with %q", name, err, c.want)
		}
		var unknown *domain.UnknownError
		if errors.As(err, &unknown); c.cause != "" && (unknown == nil || unknown.Cause != c.cause) {
			t.Errorf("%s: Flags = %v, want the cause %q", name, err, c.cause)
		}
	}
}

// 出力の途中でシグナルで終わったら、読めた分の起動オプションを返さず、シグナルの名前をエラーの文に出す。
func TestKilled(t *testing.T) {
	planner := selfPlanner(t, kubeHelp+"kube-scheduler.txt", 0)
	t.Setenv(envHelpKill, "1")
	flags, err := newSource(t, planner).Flags(t.Context(), "kube-scheduler", domain.ResolvedSource{Commit: "c0ffee"})
	if err == nil || !strings.Contains(err.Error(), "signal: killed") || len(flags) > 0 {
		t.Errorf("Flags = %d flags, %v, want only an error with %q", len(flags), err, "signal: killed")
	}
	var unknown *domain.UnknownError
	if !errors.As(err, &unknown) || unknown.Cause != domain.UnknownUnreadableAnswer {
		t.Errorf("Flags = %v, want the cause %q", err, domain.UnknownUnreadableAnswer)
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

// 数は、出力の「--名前」で始まる行の数（grep -cE '^ {2,6}(-[a-z], )?--'、etcd 3.3 は字下げがタブ）と同じ。
func TestParseOldVersions(t *testing.T) {
	for _, c := range []struct {
		file  string
		count int
		want  []domain.FlagDoc
	}{
		{kubeAPIServer15, 147, []domain.FlagDoc{
			{Name: "storage-backend", Type: "string", Section: "Etcd",
				Description: "The storage backend for persistence. Options: 'etcd3' (default)."},
		}},
		{kubeController15, 113, []domain.FlagDoc{
			{Name: "leader-elect-resource-lock", Type: "endpoints", Default: `"endpoints"`, Section: "Generic",
				Description: "The type of resource object that is used for locking during leader election. Supported options are endpoints (default) and `configmaps`."},
		}},
		{kubeAPIServer5, 103, []domain.FlagDoc{
			{Name: "storage-backend", Type: "string", Section: "Flags",
				Description: "The storage backend for persistence. Options: 'etcd2' (default), 'etcd3'."},
			{Name: "insecure-port", Type: "int", Default: "8080", Section: "Flags",
				Description: "The port on which to serve unsecured, unauthenticated access. Default 8080. It is assumed that firewall rules are set up such that this port is not reachable from outside of the cluster and that port 443 on the cluster's public address is proxied to this port. This is performed by nginx in the default setup."},
		}},
		{etcd33Help, 64, []domain.FlagDoc{
			{Name: "name", Default: "default", Section: "member flags", Description: "human-readable name for this member."},
			{Name: "enable-v2", Default: "true", Section: "clustering flags", Description: "Accept etcd V2 client requests."},
			{Name: "peer-ca-file", Section: "security flags",
				Description: "[DEPRECATED]\npath to the peer server TLS CA file. '-peer-ca-file ca.crt' could be replaced by '-peer-trusted-ca-file ca.crt -peer-client-cert-auth' and etcd will perform the same."},
		}},
	} {
		t.Run(filepath.Base(c.file), func(t *testing.T) {
			flags := parseFile(t, c.file)
			if len(flags) != c.count {
				t.Errorf("%d flags, want %d", len(flags), c.count)
			}
			for _, want := range c.want {
				if got := flags[want.Name]; !reflect.DeepEqual(got, want) {
					t.Errorf("--%s =\n%+v\nwant\n%+v", want.Name, got, want)
				}
			}
		})
	}
	// v1.5.0 の pflag は、説明文の中の改行のあとを字下げしない。
	gates := parseFile(t, kubeAPIServer5)["feature-gates"].Description
	if !strings.Contains(gates, "\nAllAlpha=true|false (ALPHA - default=false)\n") {
		t.Errorf("--feature-gates of v1.5.0 = %q, want one gate on each line", gates)
	}
}

// Kubernetes v1.2 以前の pflag の形（vendor の pflag の FlagUsages の書式。実機の出力ではない）。
func TestParseOldPflag(t *testing.T) {
	const out = "Usage of /usr/local/bin/kube-apiserver:\n" +
		"      --admission-control=\"AlwaysAdmit\": Ordered list of plug-ins. Comma-delimited list of: AlwaysAdmit, AlwaysDeny\n" +
		"      --allow-privileged[=false]: If true, allow privileged containers.\n" +
		"      --bind-address=0.0.0.0: The IP address on which to serve the --read-only-port and --secure-port ports.\n" +
		"      --runtime-config=: A set of key=value pairs: api/all\nsecond line\n" +
		"  -v, --v=0: log level for V logs\n"
	flags, err := help.Parse([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.FlagDoc{
		{Name: "admission-control", Default: `"AlwaysAdmit"`, Section: "Flags", Description: "Ordered list of plug-ins. Comma-delimited list of: AlwaysAdmit, AlwaysDeny"},
		{Name: "allow-privileged", Default: "false", Section: "Flags", Description: "If true, allow privileged containers."},
		{Name: "bind-address", Default: "0.0.0.0", Section: "Flags", Description: "The IP address on which to serve the --read-only-port and --secure-port ports."},
		{Name: "runtime-config", Section: "Flags", Description: "A set of key=value pairs: api/all\nsecond line"},
		{Name: "v", Default: "0", Section: "Flags", Description: "log level for V logs"},
	}
	if !reflect.DeepEqual(flags, want) {
		t.Errorf("Parse =\n%+v\nwant\n%+v", flags, want)
	}
}

// etcd 2.x の --help は、--cors の行だけ「-」が1つ。
func TestParseEtcd2(t *testing.T) {
	flags, err := help.Parse([]byte("\nmember flags:\n\n\t--max-wals '5'\n\t\tmaximum number of wal files.\n\t-cors ''\n\t\tcomma-separated whitelist of origins.\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.FlagDoc{
		{Name: "max-wals", Default: "5", Section: "member flags", Description: "maximum number of wal files."},
		{Name: "cors", Section: "member flags", Description: "comma-separated whitelist of origins."},
	}
	if !reflect.DeepEqual(flags, want) {
		t.Errorf("Parse =\n%+v\nwant\n%+v", flags, want)
	}
}

// 古いコンポーネントは、--help を標準エラーに出して終了コード 2 で終わる。
func TestFlagsFromStderr(t *testing.T) {
	t.Setenv(envHelpStderr, "pflag: help requested")
	flags, err := newSource(t, selfPlanner(t, kubeAPIServer5, 2)).Flags(t.Context(), "kube-apiserver", domain.ResolvedSource{})
	if err != nil || len(flags) != 103 {
		t.Errorf("Flags = %d flags, %v, want 103", len(flags), err)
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
	if _, err := help.New(nil, nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New(nil): %v", err)
	}
	missing := filepath.Join(t.TempDir(), "etcd")
	_, err := newSource(t, plan(missing, nil)).Flags(ctx, "etcd", domain.ResolvedSource{})
	var unknown *domain.UnknownError
	if !errors.As(err, &unknown) || unknown.Cause != domain.UnknownNotBuilt {
		t.Errorf("not built: %v, want the cause %q", err, domain.UnknownNotBuilt)
	} else if want := "help flag docs: etcd is not built yet (" + missing + "): " + domain.ErrNotReady.Error(); err.Error() != want {
		t.Errorf("not built: %q, want %q", err, want)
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
