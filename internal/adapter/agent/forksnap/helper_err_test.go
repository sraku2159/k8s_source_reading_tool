package forksnap_test

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ヘルパーが思いがけず終わったら、Hits が閉じたのを見てすぐに Err を呼んでも、終わった理由を返す（forkcapture は、これで「スナップショットを
// 作れなかった」と知らせる）。すき間はごく短いので、本物のプロセスを何度も終わらせて確かめる。
func TestHelperErrIsKnownWhenHitsClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "helper")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho '{\"ready\":{}}'\nexit 3\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	h := &forksnap.Helper{Path: path}
	const workers, rounds = 8, 150
	var unknown atomic.Int32
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for range rounds {
				s, err := h.Fork(t.Context(), domain.Process{PID: 1 << 30, BinaryPath: "x", Component: "c"})
				if err != nil {
					t.Error(err)
					return
				}
				for range s.Hits() {
				}
				switch err := s.Err(); {
				case err == nil:
					unknown.Add(1)
				case errors.Is(err, forksnap.ErrClosed):
					t.Errorf("Err = %v, want the exit of the helper", err)
				}
			}
		})
	}
	wg.Wait()
	if n := unknown.Load(); n > 0 {
		t.Errorf("Err was nil right after Hits closed in %d of %d helpers", n, workers*rounds)
	}
}
