// Package fake は、プロセスにシグナルを送らないフェイクの agent.Dumper。止めたことにした PID を覚え、止めているものだけ
// 小さなダンプのファイルを書く。フェイクのビルドと起動の実装（componentruntime/fake）の PID は実在しないので、本物の
// procdump の代わりに使う。
package fake

import (
	"context"
	"fmt"
	"os"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Dumper はフェイクの agent.Dumper。
type Dumper struct {
	mu     sync.Mutex
	frozen map[int]bool
}

var _ agent.Dumper = (*Dumper)(nil)

// New は、何も止めていない Dumper を返す。
func New() *Dumper { return &Dumper{frozen: map[int]bool{}} }

// Freeze は pids を止めたことにする。
func (d *Dumper) Freeze(_ context.Context, pids []int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, p := range pids {
		d.frozen[p] = true
	}
	return nil
}

// Dump は、止めたことにした pid のダンプとして、短い中身のファイルを 0600 で書く。止めていなければ
// domain.ErrNotReady を返す。
func (d *Dumper) Dump(_ context.Context, pid int, core string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.frozen[pid] {
		return fmt.Errorf("fake dumper: process %d is not frozen: %w", pid, domain.ErrNotReady)
	}
	return os.WriteFile(core, []byte(fmt.Sprintf("fake core of process %d\n", pid)), 0o600)
}

// Thaw は pids を動かしたことにする。
func (d *Dumper) Thaw(_ context.Context, pids []int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, p := range pids {
		delete(d.frozen, p)
	}
	return nil
}

// Frozen は、pid を止めたことにしているかを返す。
func (d *Dumper) Frozen(pid int) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.frozen[pid]
}
