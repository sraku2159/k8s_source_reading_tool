// Package fake は port.Environment の偽の実装。マシンは作らず、状態だけを持つ。
// コマンドは Runner が実行する。Runner を指定しなければ、このプロセスと同じマシンで os/exec で実行する。
package fake

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Runner はコマンドを実行して終了コードを返す。
type Runner func(ctx context.Context, cmd domain.Command) (int, error)

// Environment は port.Environment の偽の実装。
type Environment struct {
	runner Runner

	mu       sync.Mutex
	spec     *domain.MachineSpec
	commands []domain.Command
}

var _ port.Environment = (*Environment)(nil)

// New は Environment を返す。runner が nil なら LocalRunner を使う。
func New(runner Runner) *Environment {
	if runner == nil {
		runner = LocalRunner
	}
	return &Environment{runner: runner}
}

// LocalRunner は、このプロセスと同じマシンでコマンドを実行する。
func LocalRunner(ctx context.Context, c domain.Command) (int, error) {
	if len(c.Args) == 0 {
		return 0, errors.New("fake environment: empty command")
	}
	cmd := exec.CommandContext(ctx, c.Args[0], c.Args[1:]...)
	cmd.Env = append(os.Environ(), c.Env...)
	cmd.Dir = c.Dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	if err != nil {
		return 0, err
	}
	return 0, nil
}

// Commands は、これまでに Exec に渡されたコマンドを返す。
func (e *Environment) Commands() []domain.Command {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]domain.Command(nil), e.commands...)
}

// Create は port.Environment を満たす。
func (e *Environment) Create(_ context.Context, spec domain.MachineSpec) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.spec != nil && *e.spec != spec {
		return fmt.Errorf("fake environment: machine %q already exists with another spec: %w", e.spec.Name, domain.ErrAlreadyExists)
	}
	e.spec = &spec
	return nil
}

// Destroy は port.Environment を満たす。
func (e *Environment) Destroy(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.spec = nil
	return nil
}

// Status は port.Environment を満たす。
func (e *Environment) Status(context.Context) (domain.EnvironmentState, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.spec == nil {
		return domain.EnvironmentNotCreated, nil
	}
	return domain.EnvironmentRunning, nil
}

// Exec は port.Environment を満たす。
func (e *Environment) Exec(ctx context.Context, cmd domain.Command) (int, error) {
	e.mu.Lock()
	created := e.spec != nil
	if created {
		e.commands = append(e.commands, cmd)
	}
	e.mu.Unlock()
	if !created {
		return 0, fmt.Errorf("fake environment: machine is not created: %w", domain.ErrNotReady)
	}
	return e.runner(ctx, cmd)
}

// Address は port.Environment を満たす。偽のマシンのポートは localhost でそのまま開ける。
func (e *Environment) Address(_ context.Context, port int) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.spec == nil {
		return "", fmt.Errorf("fake environment: machine is not created: %w", domain.ErrNotReady)
	}
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), nil
}
