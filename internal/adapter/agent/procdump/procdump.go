//go:build linux

package procdump

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// DefaultGcore は gcore のコマンドのデフォルト（gdb に含まれる）。
const DefaultGcore = "gcore"

// Config は Dumper の設定。
type Config struct {
	// Gcore は gcore のコマンド。空なら DefaultGcore。
	Gcore string
	// StopTimeout は、SIGSTOP を送ってから止まったことを確かめるまで待つ長さ。0 なら 2 秒。
	StopTimeout time.Duration
}

// Dumper は agent.Dumper を満たす。
type Dumper struct{ cfg Config }

var _ agent.Dumper = (*Dumper)(nil)

// New は Dumper を返す。作るだけでは何も動かさない。
func New(cfg Config) *Dumper {
	if cfg.Gcore == "" {
		cfg.Gcore = DefaultGcore
	}
	if cfg.StopTimeout <= 0 {
		cfg.StopTimeout = 2 * time.Second
	}
	return &Dumper{cfg: cfg}
}

// Freeze は、pids のすべてに続けて SIGSTOP を送り、すべてが止まった（/proc の状態が T）ことを確かめる。
// SIGSTOP は届くまでに少し間があるので、止まるのを待ってから返す（そのあとのダンプを同じ瞬間にするため）。
func (d *Dumper) Freeze(ctx context.Context, pids []int) error {
	for _, pid := range pids {
		if err := validPID(pid); err != nil {
			return err
		}
	}
	var errs []error
	for _, pid := range pids {
		if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
			errs = append(errs, fmt.Errorf("procdump: stop %d: %w", pid, err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	deadline := time.Now().Add(d.cfg.StopTimeout)
	for _, pid := range pids {
		for {
			state, err := procState(pid)
			if err != nil {
				return fmt.Errorf("procdump: state of %d: %w", pid, err)
			}
			if state == 'T' || state == 't' {
				break
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("procdump: process %d did not stop (state %c)", pid, state)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Millisecond):
			}
		}
	}
	return nil
}

// procState は /proc/<pid>/stat の状態の文字を返す。
func procState(pid int) (byte, error) {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, err
	}
	// 2つ目の項目（コマンドの名前）は括弧で囲まれ、空白や括弧を含みうるので、最後の ')' の後ろを読む。
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 || i+2 >= len(s) {
		return 0, fmt.Errorf("unexpected /proc/%d/stat", pid)
	}
	return s[i+2], nil
}

// Dump は、gcore で pid のコアダンプを core に書き、持ち主だけが読める権限（0600）にする。ダンプにはプロセスの
// メモリの中身（鍵やトークン）が入るため、gcore が書いているあいだも、持ち主だけが入れるディレクトリ（0700）の中に
// 置く。gcore は止まっているプロセスを止めたまま残す。
func (d *Dumper) Dump(ctx context.Context, pid int, core string) error {
	if err := validPID(pid); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(core), ".gcore-")
	if err != nil {
		return fmt.Errorf("procdump: %w", err)
	}
	defer os.RemoveAll(tmp)
	// gcore は <prefix>.<pid> に書く。
	prefix := filepath.Join(tmp, "core")
	out := prefix + "." + strconv.Itoa(pid)
	cmd := exec.CommandContext(ctx, d.cfg.Gcore, "-o", prefix, strconv.Itoa(pid))
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("procdump: gcore %d: %w: %s", pid, err, strings.TrimSpace(lastLine(output)))
	}
	if err := os.Chmod(out, 0o600); err != nil {
		return fmt.Errorf("procdump: %w", err)
	}
	if err := os.Rename(out, core); err != nil {
		return fmt.Errorf("procdump: %w", err)
	}
	return nil
}

// validPID は、シグナルを送ってよい PID か確かめる。0 以下の PID に kill を送ると、プロセスグループや
// すべてのプロセスに届くため。
func validPID(pid int) error {
	if pid <= 0 {
		return fmt.Errorf("procdump: invalid PID %d: %w", pid, domain.ErrInvalidArgument)
	}
	return nil
}

func lastLine(b []byte) string {
	s := strings.TrimRight(string(b), "\n")
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// Thaw は pids のすべてに SIGCONT を送る。もうないプロセスは飛ばす。
func (d *Dumper) Thaw(_ context.Context, pids []int) error {
	for _, pid := range pids {
		if err := validPID(pid); err != nil {
			return err
		}
	}
	var errs []error
	for _, pid := range pids {
		if err := syscall.Kill(pid, syscall.SIGCONT); err != nil && !errors.Is(err, syscall.ESRCH) {
			errs = append(errs, fmt.Errorf("procdump: continue %d: %w", pid, err))
		}
	}
	return errors.Join(errs...)
}
