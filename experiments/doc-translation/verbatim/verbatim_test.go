package verbatim

import (
	"reflect"
	"testing"
)

func TestSplitFeatureGates(t *testing.T) {
	usage := "Comma-separated list of component:key=value pairs. For example: --feature-gates 'kube:featureC=true'Options are:\nkube:A=true|false (BETA - default=true)\nkube:B=true|false (ALPHA - default=false)"
	text, tail := Split(usage)
	if text != "Comma-separated list of component:key=value pairs. For example: --feature-gates 'kube:featureC=true'Options are:" {
		t.Errorf("text = %q", text)
	}
	if tail != "\nkube:A=true|false (BETA - default=true)\nkube:B=true|false (ALPHA - default=false)" {
		t.Errorf("tail = %q", tail)
	}
	if text+tail != usage {
		t.Error("text+tail must restore the usage")
	}
}

func TestSplitWithoutList(t *testing.T) {
	usage := "Version format could only be major.minor.\nOptions are: kube=1.33..1.36(default:1.36)\nIf the component is not specified, defaults to \"kube\""
	text, tail := Split(usage)
	if text != usage || tail != "" {
		t.Errorf("got %q / %q", text, tail)
	}
}

func TestTokens(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{
			"If blank, the --bind-address will be used.",
			[]string{"--bind-address"},
		},
		{
			"The duration to cache 'authorized' responses from the webhook authorizer.",
			[]string{"'authorized'"},
		},
		{
			"the host's default interface will be used.",
			nil,
		},
		{
			"Examples of valid expressions are '//example\\.com(:|$)' and '^https://example\\.com(:|$)'",
			[]string{"'//example\\.com(:|$)'", "'^https://example\\.com(:|$)'"},
		},
		{
			"See https://kubernetes.io/docs/reference/access-authn-authz/authentication/ for details.",
			[]string{"https://kubernetes.io/docs/reference/access-authn-authz/authentication/"},
		},
		{
			"If set, the file /var/run/kubernetes/foo.crt is used. Default is 1m0s or 10s.",
			[]string{"/var/run/kubernetes/foo.crt", "1m0s", "10s"},
		},
		{
			"List of allowed origins for CORS, comma separated. Requires enabling feature gate (ExternalServiceAccountTokenSigner)",
			[]string{"CORS", "ExternalServiceAccountTokenSigner"},
		},
		{
			"the pod will be moved from unschedulablePods to backoffQ or activeQ.",
			[]string{"unschedulablePods", "backoffQ", "activeQ"},
		},
		{
			"Options are: kube=1.33..1.36(default:1.36)",
			[]string{"kube=1.33..1.36", "default:1.36"},
		},
		{
			"Comma-delimited list of: AlwaysAdmit, AlwaysDeny, LimitRanger, Priority, ResourceQuota. The order",
			[]string{"AlwaysAdmit, AlwaysDeny, LimitRanger, Priority, ResourceQuota"},
		},
		{
			"All controllers: bootstrap-signer-controller, cronjob-controller, daemonset-controller, ttl-controller\nDisabled",
			[]string{"bootstrap-signer-controller, cronjob-controller, daemonset-controller, ttl-controller"},
		},
		{
			"If true, SO_REUSEADDR will be used, and sockets in TIME_WAIT state are released.",
			[]string{"SO_REUSEADDR", "TIME_WAIT"},
		},
		{
			"WARNING: the token MUST NOT be shared over HTTP.",
			[]string{"HTTP"},
		},
		{
			"Max of two dual-stack CIDRs is allowed. Use 0 for unlimited, at most 100.",
			[]string{"CIDR", "0", "100"},
		},
		{
			"in the kube-system namespace, see the 'extension-apiserver-authentication' configmap",
			[]string{"kube-system", "'extension-apiserver-authentication'"},
		},
		{
			"The format is \"<key>=<value>\" and the path is host:port/debug/pprof/.",
			[]string{"\"<key>=<value>\"", "host:port/debug/pprof/"},
		},
	}
	for _, c := range cases {
		got := Tokens(c.in)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("Tokens(%q)\n got  %q\n want %q", c.in, got, c.want)
		}
	}
}

func TestMissingCountsWholeTokens(t *testing.T) {
	cases := []struct {
		src, dst string
		want     []string
	}{
		// 部分文字列で数えると、"10" の中の "1" や "--foo-bar" の中の "--foo" で見逃す。
		{"Use 1 or 10 workers.", "10 個のワーカーを使います。", []string{"1"}},
		{"Set --foo or --foo-bar.", "--foo-bar を設定します。", []string{"--foo"}},
		{"Uses TLS 1.2.", "TLS 1.2 を使います。", nil},
		// 訳文では日本語の文字と隣り合っても語として取り出す。
		{"Probes /livez and /readyz.", "/livez と、/readyz を調べます。", nil},
		{"See https://example.com/a.html for details.", "詳しくは https://example.com/a.html。", nil},
		// 大文字の略語の複数形の s は落としてよい。
		{"Two APIs.", "2つの API です。", nil},
	}
	for _, c := range cases {
		if got := Missing(c.src, c.dst); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Missing(%q, %q) = %q, want %q", c.src, c.dst, got, c.want)
		}
	}
}

func TestMissing(t *testing.T) {
	src := "Use --foo or --foo with 'bar' and 10s."
	if m := Missing(src, "--foo または --foo を 'bar' と 10s で使います。"); len(m) != 0 {
		t.Errorf("unexpected missing %q", m)
	}
	m := Missing(src, "--foo を「bar」と10秒で使います。")
	want := []string{"--foo", "'bar'", "10s"}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("Missing = %q, want %q", m, want)
	}
}
