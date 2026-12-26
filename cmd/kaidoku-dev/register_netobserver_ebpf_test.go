//go:build linux

package main

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/netobserver/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// -use netobserver=ebpf で eBPF の実装を選べ、コンテナに置いたコンポーネントにだけアタッチする（作るだけではカーネルに
// 何も読み込まない）。
func TestNetObserverEBPF(t *testing.T) {
	o, err := netObservers.Select(Env{Components: []domain.ComponentName{"kube-proxy"}}, map[string]string{"netobserver": "ebpf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := o.(*ebpf.Observer); !ok {
		t.Fatalf("-use netobserver=ebpf gave %T, want *ebpf.Observer", o)
	}
	if _, err := o.Attach(t.Context(), "etcd"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Attach(etcd) = %v, want ErrNotFound", err)
	}
}
