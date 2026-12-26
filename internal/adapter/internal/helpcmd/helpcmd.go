// Package helpcmd は、コンポーネントのバイナリを --help で実行して、出力を読む。出力の意味は呼ぶ側が読み取る。アダプターの中だけで
// 使う（internal）。
package helpcmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// timeout は --help を待つ時間。
const timeout = time.Minute

// MaxOutput は、標準出力と標準エラーのそれぞれで読む上限のバイト数（v1.36.0 の kube-apiserver で約 66KB）。
const MaxOutput = 16 << 20

// Output は --help の出力。
type Output struct {
	Stdout, Stderr []byte
	Status         string // 終わり方（例: exit status 2）
}

// Run は、env の環境変数を足して binary --help を実行し、出力を返す。出力はパイプに向けるので、端末の幅で折り返さない。
// 終了コードが 0 でなくてもエラーにしない（解析できるかは呼ぶ側が決める）。シグナルで終わったときは、出力が途中までかもしれないので
// 返さない。読み取れない理由（時間切れ、実行できない、シグナルで終わった、出力が大きすぎる）は domain.UnknownError で付ける。
func Run(ctx context.Context, binary string, env []string) (Output, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--help")
	cmd.Dir = filepath.Dir(binary)
	cmd.Env = append(os.Environ(), env...)
	stdout := &limitedBuffer{max: MaxOutput}
	stderr := &limitedBuffer{max: MaxOutput}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return Output{}, &domain.UnknownError{Cause: domain.UnknownTimedOut, Err: ctx.Err()}
	}
	if stdout.over || stderr.over {
		return Output{}, &domain.UnknownError{
			Cause: domain.UnknownUnreadableAnswer,
			Err:   fmt.Errorf("output is larger than %d bytes", MaxOutput),
		}
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return Output{}, &domain.UnknownError{Cause: domain.UnknownNotRun, Err: err}
	}
	if exit != nil && signaled(exit.ProcessState) {
		return Output{}, &domain.UnknownError{
			Cause: domain.UnknownUnreadableAnswer,
			Err:   fmt.Errorf("terminated before the output was complete: %w", exit),
		}
	}
	return Output{Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes(), Status: cmd.ProcessState.String()}, nil
}

// signaled は、終わったプロセスの状態 s が、シグナルで終わったことを表すかを返す。
func signaled(s *os.ProcessState) bool {
	ws, ok := s.Sys().(syscall.WaitStatus)
	return ok && ws.Signaled()
}

// limitedBuffer は、先頭の max バイトを残し、超えたら over を true にして残りを捨てる。書く側は止めない。bytes.Buffer を
// 埋め込むと、io.Copy が Write の代わりに ReadFrom を呼び、上限が効かなくなる。
type limitedBuffer struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); len(p) > room {
		b.over = true
		b.buf.Write(p[:max(room, 0)])
		return len(p), nil
	}
	return b.buf.Write(p)
}
