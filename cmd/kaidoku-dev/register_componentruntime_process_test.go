package main

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/x509issuer"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// コンテナに分けたとき（-host kube-apiserver=<コンテナ>）だけ、kubeconfig の server を kube-apiserver のコンテナにする。
// 1つのマシン（-host なし）では空にして、process のデフォルト（https://localhost:6443）のままにする。
func TestAPIServerURL(t *testing.T) {
	for name, tc := range map[string]struct {
		hosts map[domain.ComponentName]string
		want  string
	}{
		"one machine":            {nil, ""},
		"no kube-apiserver host": {map[domain.ComponentName]string{componentbuiltin.Etcd: "etcd-0"}, ""},
		"in boxes": {map[domain.ComponentName]string{
			componentbuiltin.Etcd: "etcd-0", componentbuiltin.KubeAPIServer: "kube-apiserver-0",
		}, "https://kube-apiserver-0:6443"},
	} {
		if got := apiServerURL(tc.hosts); got != tc.want {
			t.Errorf("%s: apiServerURL = %q, want %q", name, got, tc.want)
		}
	}
}

// kubeconfig の server のポートは、kube-apiserver の定義が待ち受けるポート（--secure-port）と同じで、準備の確認は
// コンテナの中から 127.0.0.1 の同じポートに行く。
func TestAPIServerURLMatchesTheDefinition(t *testing.T) {
	var def domain.ComponentDefinition
	for _, d := range componentbuiltin.ControlPlane() {
		if d.Name == componentbuiltin.KubeAPIServer {
			def = d
		}
	}
	u, err := url.Parse(apiServerURL(map[domain.ComponentName]string{componentbuiltin.KubeAPIServer: "kube-apiserver-0"}))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(def.Args, "--secure-port="+u.Port()) {
		t.Errorf("kube-apiserver args %q lack --secure-port=%s", def.Args, u.Port())
	}
	ready, err := url.Parse(def.ReadyURL)
	if err != nil {
		t.Fatal(err)
	}
	if ready.Hostname() != "127.0.0.1" || ready.Port() != u.Port() {
		t.Errorf("kube-apiserver ReadyURL %q, want 127.0.0.1:%s", def.ReadyURL, u.Port())
	}
}

// コンテナのエージェントの Env から作った設定は、コンテナに置いたコンポーネントだけを受け持ち、kube-controller-manager と
// kube-scheduler の kubeconfig が kube-apiserver のコンテナを向く。-host のない Env では今までどおり localhost を向き、
// すべてのコンポーネントを受け持つ。
func TestProcessConfig(t *testing.T) {
	hosts := map[domain.ComponentName]string{
		componentbuiltin.Etcd: "etcd-0", componentbuiltin.KubeAPIServer: "kube-apiserver-0",
		componentbuiltin.KubeControllerManager: "kube-controller-manager-0", componentbuiltin.KubeScheduler: "kube-scheduler-0",
	}
	for name, tc := range map[string]struct {
		env        Env
		wantServer string
	}{
		"one machine": {Env{}, x509issuer.DefaultAPIServerURL},
		"in boxes": {Env{
			Components: []domain.ComponentName{componentbuiltin.KubeScheduler},
			Hosts:      hosts,
		}, "https://kube-apiserver-0:" + strconv.Itoa(componentbuiltin.KubeAPIServerSecurePort)},
	} {
		t.Run(name, func(t *testing.T) {
			tc.env.WorkDir = t.TempDir()
			cfg, err := processConfig(tc.env)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(cfg.Components, tc.env.Components) {
				t.Errorf("Components = %v, want %v", cfg.Components, tc.env.Components)
			}
			for _, def := range componentbuiltin.ControlPlane() {
				if def.Name != componentbuiltin.KubeControllerManager && def.Name != componentbuiltin.KubeScheduler {
					continue
				}
				dir := filepath.Join(tc.env.WorkDir, "certs")
				if err := cfg.Certificates.Issue(context.Background(), def.Name, def.Certificates, dir); err != nil {
					t.Fatalf("Issue for %s: %v", def.Name, err)
				}
				b, err := os.ReadFile(filepath.Join(dir, string(def.Name)+".kubeconfig"))
				if err != nil {
					t.Fatal(err)
				}
				if want := "server: " + strconv.Quote(tc.wantServer) + "\n"; !strings.Contains(string(b), want) {
					t.Errorf("%s.kubeconfig:\n%s\nwant %q", def.Name, b, want)
				}
			}
		})
	}
}
