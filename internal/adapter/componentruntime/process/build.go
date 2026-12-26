package process

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Build は port.BuildRunner を満たす。
func (r *Runtime) Build(ctx context.Context, name domain.ComponentName, plan domain.BuildPlan, settings domain.Settings) error {
	c, err := r.component(name)
	if err != nil {
		return err
	}
	if len(plan.Command.Args) == 0 || !filepath.IsAbs(plan.Binary) {
		return fmt.Errorf("process runtime: build plan of %q needs a command and an absolute binary path: %w", name, domain.ErrInvalidArgument)
	}
	if err := r.produce(c, settings, func() (string, error) { return r.runBuild(ctx, c, plan) }); err != nil {
		return fmt.Errorf("process runtime: build %q: %w", name, err)
	}
	return nil
}

// InstallBuild は、ほかのコンテナ（ビルドのコンテナ）がビルドしたバイナリ binary（コンテナの中の絶対パス）を、ビルドの結果として
// 取り込む（docs/decisions/0006-runtime-topology.md）。ビルドのコマンドを実行しないことのほかは Build と同じで、
// binary をディレクトリに複製し、成功したら次の Start と Restart はその複製と settings で起動する。失敗したら前の
// ビルドの結果を使い続ける。ビルドの状態とプロセスの状態の変わり方、ログも Build と同じ。
func (r *Runtime) InstallBuild(_ context.Context, name domain.ComponentName, binary string, settings domain.Settings) error {
	c, err := r.component(name)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(binary) {
		return fmt.Errorf("process runtime: install a build of %q needs an absolute binary path: %w", name, domain.ErrInvalidArgument)
	}
	err = r.produce(c, settings, func() (string, error) {
		r.mu.Lock()
		r.log(c, domain.LogBuild, "install a build: "+binary)
		r.mu.Unlock()
		return r.copyBinary(c.def.Name, binary)
	})
	if err != nil {
		return fmt.Errorf("process runtime: install a build of %q: %w", name, err)
	}
	return nil
}

// MarkBuildRunning は、ほかのコンテナ（ビルドのコンテナ）でコンポーネントのビルドを始めたことを記録する。ビルドの状態を
// domain.BuildRunning にし、止まっていれば domain.StateBuilding にする（Build の始まりと同じ）。続けて
// InstallBuild か MarkBuildFailed で終える。ビルドのあいだも起動と停止はできる（ほかのコンテナのビルドを待たない）。
func (r *Runtime) MarkBuildRunning(_ context.Context, name domain.ComponentName) error {
	c, err := r.component(name)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c.build = domain.BuildStatus{Phase: domain.BuildRunning, Time: time.Now()}
	if c.proc != nil {
		r.notify(c, "")
	} else {
		r.setState(c, domain.StateBuilding, "")
	}
	return nil
}

// MarkBuildFailed は、ほかのコンテナでのビルドが reason で失敗したことを記録する。ビルドの状態を domain.BuildFailed
// にし、止まっていれば domain.StateFailed にする（Build の失敗と同じ）。前に成功したビルドの結果は使い続ける。
func (r *Runtime) MarkBuildFailed(_ context.Context, name domain.ComponentName, reason string) error {
	c, err := r.component(name)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log(c, domain.LogBuild, "build failed: "+reason)
	c.build = domain.BuildStatus{Phase: domain.BuildFailed, Time: time.Now(), Reason: reason}
	if c.proc != nil {
		r.notify(c, reason)
	} else {
		r.setState(c, domain.StateFailed, reason)
	}
	return nil
}

// produce は、result でビルドの結果（ディレクトリの中の複製のパス）を作り、成功したら次の起動に使う結果にする。
// Build と InstallBuild が共有する、ビルドの状態とプロセスの状態の変化、複製の入れ替えと古い複製の片付け。
func (r *Runtime) produce(c *component, settings domain.Settings, result func() (string, error)) error {
	c.buildMu.Lock()
	defer c.buildMu.Unlock()
	// 止まっているコンポーネントは、ビルドのあいだ起動させない。動いているコンポーネントは、ビルドのあいだも
	// 止めたり起動し直したりできる。
	c.procMu.Lock()
	r.mu.Lock()
	running := c.proc != nil
	c.build = domain.BuildStatus{Phase: domain.BuildRunning, Time: time.Now()}
	r.reportBuild(c, running, domain.StateBuilding, "")
	r.mu.Unlock()
	if running {
		c.procMu.Unlock()
	}

	binary, buildErr := result()
	if running {
		// 複製の入れ替えと古い複製の片付けを、起動と重ねない。
		c.procMu.Lock()
	}
	defer c.procMu.Unlock()

	if buildErr != nil {
		r.failBuild(c, running, buildErr.Error())
		return buildErr
	}
	keep := r.succeedBuild(c, running, binary, settings)
	r.removeOldCopies(c, keep)
	return nil
}

// reportBuild は、ビルドの状態の変化を知らせる。動いているコンポーネントは状態を変えずに知らせ、止まっている
// コンポーネントは st に移す。r.mu を持って呼ぶ。
func (r *Runtime) reportBuild(c *component, running bool, st domain.ComponentState, reason string) {
	if running {
		r.notify(c, reason)
		return
	}
	r.setState(c, st, reason)
}

// failBuild は、ビルドの失敗を c に記録する。
func (r *Runtime) failBuild(c *component, running bool, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log(c, domain.LogBuild, "build failed: "+reason)
	c.build = domain.BuildStatus{Phase: domain.BuildFailed, Time: time.Now(), Reason: reason}
	r.reportBuild(c, running, domain.StateFailed, reason)
}

// succeedBuild は、ビルドの成功を c に記録し、残す複製のディレクトリ（今のビルドと、動いているプロセスのもの）を返す。
func (r *Runtime) succeedBuild(c *component, running bool, binary string, settings domain.Settings) map[string]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	c.binary = binary
	c.settings = cloneSettings(settings)
	c.build = domain.BuildStatus{Phase: domain.BuildSucceeded, Time: time.Now()}
	r.log(c, domain.LogBuild, "build succeeded: "+binary)
	// エージェントを起動し直しても前のビルドで起動できるよう、ディレクトリに記録を残す。書けなくてもビルドは失敗に
	// しない（起動し直すまでは、メモリの記録で動く）。
	if err := r.saveLastBuild(c.def.Name, binary, c.settings, c.build.Time); err != nil {
		r.log(c, domain.LogBuild, "record the last successful build: "+err.Error())
	}
	r.reportBuild(c, running, domain.StateStopped, "")
	keep := map[string]bool{filepath.Dir(binary): true}
	if c.proc != nil {
		keep[filepath.Dir(c.proc.binary)] = true
	}
	return keep
}

// runBuild は、計画のコマンドを自分のプロセスグループで実行し、成功したら計画の Binary を複製して、
// 複製のパスを返す。ctx が終わったら、コマンドのプロセスグループを止める。
func (r *Runtime) runBuild(ctx context.Context, c *component, plan domain.BuildPlan) (string, error) {
	args := plan.Command.Args
	stdout, stderr := r.newLineWriter(c, domain.LogBuild), r.newLineWriter(c, domain.LogBuild)
	rename, err := editedNames(plan.Source)
	stdout.rewrite, stderr.rewrite = rename, rename
	r.mu.Lock()
	r.log(c, domain.LogBuild, "$ cd "+plan.Command.Dir+" && "+strings.Join(args, " "))
	if err != nil {
		// 名前を直せなくてもビルドはできるので、理由をログに残して続ける。
		r.log(c, domain.LogBuild, err.Error())
	}
	r.mu.Unlock()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = plan.Command.Dir
	cmd.Env = append(os.Environ(), plan.Command.Env...)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = waitDelay
	err = cmd.Run()
	stdout.Flush()
	stderr.Flush()
	if err != nil {
		return "", fmt.Errorf("build command: %w", err)
	}
	if r.cfg.AfterBuild != nil {
		out := r.newLineWriter(c, domain.LogBuild)
		err := r.cfg.AfterBuild(ctx, plan, out)
		out.Flush()
		if err != nil {
			return "", fmt.Errorf("after the build: %w", err)
		}
	}
	return r.copyBinary(c.def.Name, plan.Binary)
}

// copyBinary は、src を <Dir>/<コンポーネント>/builds の下の新しいディレクトリに複製し、複製のパスを返す。
func (r *Runtime) copyBinary(name domain.ComponentName, src string) (string, error) {
	builds := filepath.Join(r.componentDir(name), "builds")
	if err := os.MkdirAll(builds, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(builds, "build-")
	if err != nil {
		return "", err
	}
	dst := filepath.Join(dir, filepath.Base(src))
	if err := copyFile(src, dst); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("copy the built binary %s: %w", src, err)
	}
	return dst, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if info, err := in.Stat(); err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// removeOldCopies は、keep にない複製のディレクトリを消す。消せなくてもビルドは失敗させず、ログに残す。
func (r *Runtime) removeOldCopies(c *component, keep map[string]bool) {
	builds := filepath.Join(r.componentDir(c.def.Name), "builds")
	entries, err := os.ReadDir(builds)
	if err != nil {
		return
	}
	for _, e := range entries {
		dir := filepath.Join(builds, e.Name())
		if keep[dir] {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			r.mu.Lock()
			r.log(c, domain.LogBuild, "remove an old copy: "+err.Error())
			r.mu.Unlock()
		}
	}
}

// LastBuild は port.BuildRunner を満たす。
func (r *Runtime) LastBuild(_ context.Context, name domain.ComponentName) (domain.BuildStatus, error) {
	c, err := r.component(name)
	if err != nil {
		return domain.BuildStatus{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return c.build, nil
}
