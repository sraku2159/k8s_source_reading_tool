package flagdoc_test

import (
	"errors"
	"os"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/flagdoc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdocsource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdocsource/help"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 本物の --help の出力（help のテストのデータと同じもの）。
const (
	newHelp = "../../../../experiments/doc-translation/testdata/help/"
	oldHelp = "../../flagdocsource/help/testdata/"
)

// sourceOf は、--help の出力 file を component の起動オプションにした Source を返す。
func sourceOf(t *testing.T, component domain.ComponentName, file string) flagdoc.Source {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	docs, err := help.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	flags := fake.New()
	flags.Add(component, docs...)
	s, err := flagdoc.New(flags)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// バージョンごとの --help から集めた事実が、機能の候補を選ぶ条件（docs/decisions/0036-dynamic-capabilities.md の
// 「機能ごとの決め方」）に使える値になる。
func TestContract(t *testing.T) {
	for _, c := range []struct {
		name      string
		component domain.ComponentName
		file      string
		present   map[domain.FactKey]string
		absent    []domain.FactKey
	}{
		{"v1.36 kube-apiserver", "kube-apiserver", newHelp + "kube-apiserver.txt", map[domain.FactKey]string{
			"flag:--storage-backend":         "The storage backend for persistence. Options: 'etcd3' (default).",
			"flag-default:--storage-backend": "",
			"flag-default:--secure-port":     "6443",
		}, []domain.FactKey{"flag:--insecure-port", "flag-default:--insecure-port"}},
		{"v1.36 kube-controller-manager", "kube-controller-manager", newHelp + "kube-controller-manager.txt", map[domain.FactKey]string{
			"flag-default:--leader-elect-resource-lock": "leases",
			"flag-default:--secure-port":                "10257",
		}, []domain.FactKey{"flag:--port"}},
		{"v1.15 kube-apiserver", "kube-apiserver", oldHelp + "kube-apiserver-1.15.txt", map[domain.FactKey]string{
			"flag:--storage-backend":       "The storage backend for persistence. Options: 'etcd3' (default).",
			"flag-default:--insecure-port": "8080",
			"flag-default:--secure-port":   "6443",
		}, []domain.FactKey{"flag:--no-such-flag"}},
		{"v1.15 kube-controller-manager", "kube-controller-manager", oldHelp + "kube-controller-manager-1.15.txt", map[domain.FactKey]string{
			"flag-default:--leader-elect-resource-lock": "endpoints",
			"flag-default:--secure-port":                "10257",
			"flag-default:--port":                       "10252",
		}, []domain.FactKey{"flag:--no-such-flag"}},
		{"v1.5 kube-apiserver", "kube-apiserver", oldHelp + "kube-apiserver-1.5.txt", map[domain.FactKey]string{
			"flag:--storage-backend":     "The storage backend for persistence. Options: 'etcd2' (default), 'etcd3'.",
			"flag-default:--secure-port": "6443",
		}, []domain.FactKey{"flag:--service-account-issuer"}},
		{"etcd v3.3", "etcd", oldHelp + "etcd-3.3.txt", map[domain.FactKey]string{
			"flag-default:--enable-v2": "true",
			"flag:--data-dir":          "path to the data directory.",
		}, []domain.FactKey{"flag:--feature-gates"}},
		{"etcd v3.6", "etcd", oldHelp + "etcd.txt", map[domain.FactKey]string{
			"flag-default:--data-dir": "${name}.etcd",
		}, []domain.FactKey{"flag:--enable-v2"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			contract.RunFactSource(t, func(t *testing.T) contract.FactSourceFixture {
				return contract.FactSourceFixture{
					Source:  sourceOf(t, c.component, c.file),
					Target:  domain.FactTarget{Component: c.component},
					Present: c.present,
					Absent:  c.absent,
				}
			})
		})
	}
}

func TestFactsOfABadKey(t *testing.T) {
	s := sourceOf(t, "etcd", oldHelp+"etcd.txt")
	facts, err := s.Facts(t.Context(), domain.FactTarget{Component: "etcd"}, []domain.FactKey{"flag:name"})
	if err != nil {
		t.Fatal(err)
	}
	if state, _ := facts.State("flag:name"); state != domain.FactUnknown {
		t.Errorf("flag:name without -- is %s, want unknown", state)
	}
}

func TestNewErrors(t *testing.T) {
	if _, err := flagdoc.New(nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New(nil) = %v, want ErrInvalidArgument", err)
	}
}
