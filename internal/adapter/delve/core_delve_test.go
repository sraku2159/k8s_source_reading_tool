//go:build linux && (delve_v1_26 || delve_v1_27 || delve_old)

// CoreOpener を本物の Delve で確かめる。動かし方は contract_delve_test.go と同じ。加えて gcore（gdb に含まれる）が要る。
package delve_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/procdump"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// localSnapshots は、このプロセスの中でダンプを取って開く port.Snapshots。コンテナのエージェントと同じく、
// <dir>/<ID>/<コンポーネント>.core とバイナリの複製 <コンポーネント>.bin を置き、CoreOpener に渡す。
type localSnapshots struct {
	dir    string
	dumper *procdump.Dumper
	opener *delve.CoreOpener

	mu    sync.Mutex
	next  int
	taken map[domain.SnapshotID]domain.Snapshot
}

func (s *localSnapshots) Take(ctx context.Context, ps []domain.Process) (domain.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	id := domain.SnapshotID(fmt.Sprintf("s%d", s.next))
	dir := filepath.Join(s.dir, string(id))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return domain.Snapshot{}, err
	}
	pids := make([]int, len(ps))
	for i, p := range ps {
		pids[i] = p.PID
	}
	if err := s.dumper.Freeze(ctx, pids); err != nil {
		return domain.Snapshot{}, err
	}
	defer func() { _ = s.dumper.Thaw(context.WithoutCancel(ctx), pids) }()
	snap := domain.Snapshot{ID: id, TakenAt: time.Now()}
	for _, p := range ps {
		core := filepath.Join(dir, string(p.Component)+".core")
		if err := s.dumper.Dump(ctx, p.PID, core); err != nil {
			_ = os.RemoveAll(dir)
			return domain.Snapshot{}, err
		}
		bin, err := os.ReadFile(p.BinaryPath)
		if err != nil {
			_ = os.RemoveAll(dir)
			return domain.Snapshot{}, err
		}
		if err := os.WriteFile(filepath.Join(dir, string(p.Component)+".bin"), bin, 0o700); err != nil {
			_ = os.RemoveAll(dir)
			return domain.Snapshot{}, err
		}
		st, err := os.Stat(core)
		if err != nil {
			_ = os.RemoveAll(dir)
			return domain.Snapshot{}, err
		}
		snap.Dumps = append(snap.Dumps, domain.ComponentDump{Component: p.Component, PID: p.PID, Size: st.Size()})
	}
	s.taken[id] = snap
	return snap, nil
}

func (s *localSnapshots) List(context.Context) ([]domain.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.Snapshot
	for _, snap := range s.taken {
		out = append(out, snap)
	}
	return out, nil
}

func (s *localSnapshots) Get(_ context.Context, id domain.SnapshotID) (domain.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, ok := s.taken[id]
	if !ok {
		return domain.Snapshot{}, domain.ErrNotFound
	}
	return snap, nil
}

func (s *localSnapshots) Delete(_ context.Context, id domain.SnapshotID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.taken[id]; !ok {
		return domain.ErrNotFound
	}
	delete(s.taken, id)
	return os.RemoveAll(filepath.Join(s.dir, string(id)))
}

func (s *localSnapshots) Open(ctx context.Context, id domain.SnapshotID, c domain.ComponentName) (port.SnapshotView, error) {
	s.mu.Lock()
	_, ok := s.taken[id]
	s.mu.Unlock()
	if !ok {
		return nil, domain.ErrNotFound
	}
	base := filepath.Join(s.dir, string(id), string(c))
	return s.opener.OpenDump(ctx, base+".core", base+".bin")
}

// stopped は、/proc の状態が T（止まっている）かを返す。
func stopped(t *testing.T, pid int) bool {
	t.Helper()
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.LastIndexByte(b, ')')
	return i >= 0 && i+2 < len(b) && b[i+2] == 'T'
}

func TestCoreOpenerContract(t *testing.T) {
	dlv := dlvPath(t)
	newFixture := func(t *testing.T) contract.SnapshotsFixture {
		tg := startTarget(t)
		// 答えるまで待つ（起動の直後に止めると、ランタイムがヒープを作る前のダンプになり、goroutine がない）。
		tg.send(t, "ready")
		return contract.SnapshotsFixture{
			Snapshots: &localSnapshots{
				dir:    t.TempDir(),
				dumper: procdump.New(procdump.Config{}),
				opener: delve.NewCoreOpener(delve.Config{
					Launcher:     func(string) []string { return []string{dlv} },
					SocketParent: t.TempDir(),
					StartTimeout: time.Minute,
				}),
				taken: map[domain.SnapshotID]domain.Snapshot{},
			},
			Targets:  []domain.Process{tg.process},
			Function: "runtime.main",
			Missing:  domain.Process{Component: "etcd", PID: 303},
			Running:  func(t *testing.T, p domain.Process) bool { return !stopped(t, p.PID) },
		}
	}
	contract.RunSnapshotReader(t, newFixture)
}
