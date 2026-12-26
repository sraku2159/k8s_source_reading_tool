package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Mac の kubeconfig は、up と同じ state の Kubernetes の認証局で作り、宛先は Mac の localhost に出したポートにする。
// 2回目は同じ認証局を使い、ディレクトリは所有者だけが読める。
func TestWriteMacKubeconfig(t *testing.T) {
	state := t.TempDir()
	path, err := writeMacKubeconfig(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(state, "kubectl", "kaidoku", "admin.kubeconfig"); path != want {
		t.Errorf("path = %q, want %q", path, want)
	}
	cfg, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), "server: \"https://127.0.0.1:6443\"") {
		t.Errorf("kubeconfig does not point at the Mac's localhost:\n%s", cfg)
	}
	info, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("kubeconfig directory mode = %v, want 0700", info.Mode().Perm())
	}
	ca := func() []byte {
		b, err := os.ReadFile(filepath.Join(filepath.Dir(path), kubeCACert))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	first := ca()
	stateCA, err := filepath.Glob(filepath.Join(state, "kubernetes", "*", kubeCACert))
	if err != nil || len(stateCA) != 1 {
		t.Fatalf("Kubernetes CA in state: %v %v", stateCA, err)
	}
	if b, _ := os.ReadFile(stateCA[0]); !bytes.Equal(b, first) {
		t.Error("the kubeconfig's CA is not the Kubernetes CA that up places in the boxes")
	}
	if _, err := writeMacKubeconfig(t.Context(), state); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ca(), first) {
		t.Error("the second run replaced the CA")
	}
}

// kube-apiserver のポートを Mac に出していない定義では、kubeconfig を作らない。
func TestPlanMacKubeconfigNeedsThePublishedPort(t *testing.T) {
	def, catalog, err := phase1(phase1ImageNames(), definitions.Set{})
	if err != nil {
		t.Fatal(err)
	}
	api, err := catalog.Get(t.Context(), componentbuiltin.KubeAPIServer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planMacKubeconfig(def, api); err != nil {
		t.Errorf("planMacKubeconfig of the phase 1 definition: %v", err)
	}
	hidden := def
	hidden.Placement = make([]domain.Box, len(def.Placement))
	for i, b := range def.Placement {
		b.HostPorts = nil
		hidden.Placement[i] = b
	}
	if _, err := planMacKubeconfig(hidden, api); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("planMacKubeconfig without the published port = %v, want ErrInvalidArgument", err)
	}
}
