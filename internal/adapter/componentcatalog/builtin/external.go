package builtin

import (
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/loopback"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Kind は、コンポーネントの定義を外から置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の
// 「外部注入」）。置き換えは定義まるごとで、項目ごとには重ねない。
func Kind() definitions.Kind[domain.ComponentDefinition] {
	return definitions.Kind[domain.ComponentDefinition]{
		Name:    "components",
		Builtin: ControlPlane,
		Parse:   Load,
		ID:      func(d domain.ComponentDefinition) string { return string(d.Name) },
		Validate: func(defs []domain.ComponentDefinition) error {
			if err := domain.ValidateCatalog(defs); err != nil {
				return err
			}
			return checkSharedCertificates(defs)
		},
		External: checkExternal,
	}
}

// buildTarget は、外の定義の buildTarget に使える形。Kubernetes のビルドは make WHAT=<buildTarget> で渡し、make は
// 変数の値の $(shell ...) を実行するので、パスに使う文字だけを許す。
var buildTarget = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*(/[A-Za-z0-9_][A-Za-z0-9_-]*)*$`)

// checkExternal は、外の定義のコンポーネント d だけに求めることを確かめる。
//   - 名前は、デフォルトの定義にあるコンポーネントのどれか。新しいコンポーネントには、コンテナを足す仕組み（up の構成）が要る。
//   - buildTarget と buildTargets の target は、パスの形。
//   - 準備の確認の URL は、コンポーネントのコンテナの中（localhost）だけ。
//   - kube-apiserver の --secure-port は KubeAPIServerSecurePort。ほかのコンテナの接続先と、Mac に出すポートが
//     この値を前提にしている。
func checkExternal(d domain.ComponentDefinition) error {
	names := []domain.ComponentName{Etcd, KubeAPIServer, KubeControllerManager, KubeScheduler, KubeProxy}
	if !slices.Contains(names, d.Name) {
		return fmt.Errorf("only the built-in components %v can be replaced; adding a component is not supported yet: %w", names, domain.ErrInvalidArgument)
	}
	targets := []string{d.BuildTarget}
	for _, c := range d.BuildTargets {
		targets = append(targets, c.Value)
	}
	for _, t := range targets {
		if !buildTarget.MatchString(t) {
			return fmt.Errorf("buildTarget %q must be a path like cmd/kube-apiserver: %w", t, domain.ErrInvalidArgument)
		}
	}
	for _, u := range append([]string{d.ReadyURL}, d.ReadyFallbackURLs...) {
		if err := checkReadyURL(u); err != nil {
			return err
		}
	}
	if d.Name == KubeAPIServer {
		return checkSecurePort(d.Args)
	}
	return nil
}

// checkSecurePort は、args の --secure-port がちょうど1つで、KubeAPIServerSecurePort であることを確かめる（2つ書くと、
// あとの値が使われる）。
func checkSecurePort(args []string) error {
	var ports []string
	for _, a := range args {
		if strings.HasPrefix(strings.TrimLeft(a, "-"), "secure-port") {
			ports = append(ports, a)
		}
	}
	if want := "--secure-port=" + strconv.Itoa(KubeAPIServerSecurePort); !slices.Equal(ports, []string{want}) {
		return fmt.Errorf("args must set the port once, as %s, which the other components and the Mac connect to (got %q): %w", want, ports, domain.ErrInvalidArgument)
	}
	return nil
}

// checkReadyURL は、準備の確認の URL s が、空か、localhost の http か https の URL であることを確かめる。
func checkReadyURL(s string) error {
	if s == "" {
		return nil
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !loopback.Is(u.Hostname()) {
		return fmt.Errorf("ready URL %q must be an http or https URL on localhost: %w", s, domain.ErrInvalidArgument)
	}
	return nil
}

// checkSharedCertificates は、複数のコンポーネントが同じ名前で頼む証明書の中身が同じで、コンテナごとに変わるひな形
// （{{...}}）を含まないことを確かめる。違うと、証明書を書き直したときに、先に起動したコンポーネントの鍵と合わなくなる。
// ひな形のあるものは、up がどのコンテナにも同じ証明書を配れない（kubernetescredentialsource/x509）。
func checkSharedCertificates(defs []domain.ComponentDefinition) error {
	seen := map[string]domain.CertificateRequest{}
	for _, d := range defs {
		for _, c := range d.Certificates {
			prev, shared := seen[c.Name]
			switch {
			case shared && !reflect.DeepEqual(prev, c):
				return fmt.Errorf("component %q: certificate %q differs from the one another component asks for: %w", d.Name, c.Name, domain.ErrInvalidArgument)
			case shared && strings.Contains(strings.Join(slices.Concat([]string{c.CommonName}, c.Organizations, c.DNSNames, c.IPAddresses), " "), "{{"):
				return fmt.Errorf("component %q: certificate %q is shared with another component and must not contain {{...}}: %w", d.Name, c.Name, domain.ErrInvalidArgument)
			}
			seen[c.Name] = c
		}
	}
	return nil
}
