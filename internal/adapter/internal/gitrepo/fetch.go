package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// StallTimeout は、http と https の取り込みで、データが届かないまま待つ時間。過ぎたら git が取り込みを失敗にする。失敗すると、次は最初から
// ダウンロードし直すことになるので、通信が短いあいだ途切れただけでは失敗にならない時間にする。
const StallTimeout = 2 * time.Minute

// leftoverAge は、書きかけの pack を、途中で終わった取り込みが残したものとみなすまでの時間。最後に書かれてからこの時間がたっていない
// ものは消さない。取り込みのあとに git がバックグラウンドで動かす gc が、まだ書いている可能性があるため。
const leftoverAge = 10 * time.Minute

// Fetch は、location のリポジトリの refspecs を、クローン dir に取り込む（git fetch）。git の出力は、1行届くたびに report に渡す。ただし、
// 取り込んだブランチとタグを1つずつ並べた行は、数が多いので渡さない。http と https では、データが StallTimeout のあいだ届かなければ
// 失敗にする。途中で終わった取り込みは、書きかけの pack（kubernetes では 1 GB を超える）を残す。それを、失敗したときと、次に取り込む前に
// 消す。失敗したときは、Git と同じ *Error を返す。その Stderr には、進み具合の行を除いた標準エラー出力が入る。
func Fetch(ctx context.Context, dir, location string, report func(domain.CommandOutput), refspecs ...string) error {
	return fetch(ctx, dir, location, 0, StallTimeout, report, refspecs...)
}

// FetchDepth は、refspecs の指すものから depth 個のコミットまでの履歴だけを取り込む。それより古い履歴がないコミットは、クローンの
// shallow というファイルに git が書く（HistoryMissing）。depth に AllHistory を渡すと、前に取り込まなかった履歴も、すべて取り込む。
// それ以外は Fetch と同じ。
func FetchDepth(ctx context.Context, dir, location string, depth int, report func(domain.CommandOutput), refspecs ...string) error {
	return fetch(ctx, dir, location, depth, StallTimeout, report, refspecs...)
}

// AllHistory は、FetchDepth に渡すと、すべての履歴を取り込む。git が「無限」とみなす値で、履歴がそろっているクローンでも使える
// （--unshallow は、そろっているとエラーになる）。
const AllHistory = 1<<31 - 1

func fetch(ctx context.Context, dir, location string, depth int, stall time.Duration, report func(domain.CommandOutput), refspecs ...string) error {
	// --quiet を付けると、--progress があっても git は受信と展開の進み具合を書かない。location は「--」のあとに置き、オプションとして
	// 解釈されないようにする。
	args := []string{"fetch", "--progress", "--force", "--no-write-fetch-head"}
	if depth > 0 {
		args = append(args, "--depth="+strconv.Itoa(depth))
	}
	args = append(append(args, "--", location), refspecs...)
	cmd := Command(ctx, dir, args...)
	// 通信の速さがこの秒数のあいだ 1 バイト/秒を下回り続けたら、git が取り込みを失敗にする（git-config の http.lowSpeedLimit と http.lowSpeedTime）。
	cmd.Env = append(cmd.Env, "GIT_HTTP_LOW_SPEED_LIMIT=1", "GIT_HTTP_LOW_SPEED_TIME="+strconv.Itoa(int(stall.Seconds())))
	// git は、SIGTERM なら、書きかけの pack と shallow.lock を消してから終わる。SIGKILL では shallow.lock が残り、次の FetchDepth が失敗する。
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	// ctx が終わって git を止めても、通信をしている子プロセス（git-remote-https）は残り、標準エラー出力を開いたままにする。閉じるのを待ち
	// 続けないように、1秒で切り上げる。
	cmd.WaitDelay = time.Second
	var messages []string
	out := &lineWriter{line: func(text string, overwritten bool) {
		o, ok := parseFetchLine(MaskURLs(text), overwritten)
		if !ok {
			return
		}
		if !o.Transient && o.Phase == "" {
			messages = append(messages, o.Text)
		}
		report(o)
	}}
	cmd.Stderr = out
	began := time.Now()
	removeLeftovers(dir, func(_ string, written time.Time) bool { return began.Sub(written) > leftoverAge })
	others := partialPacks(dir)
	err := cmd.Run()
	out.flush()
	if err == nil || errors.Is(err, exec.ErrWaitDelay) { // ErrWaitDelay は、git は成功したが、残った子プロセスを待たずに切り上げたこと
		return nil
	}
	removeLeftovers(dir, func(name string, _ time.Time) bool { return !slices.Contains(others, name) })
	if depth > 0 { // 1秒で終わらずに強制終了した git が残したとき
		_ = os.Remove(filepath.Join(dir, shallowLock))
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &Error{Args: args, Err: err, Stderr: strings.Join(messages, "\n")}
}

// partialPacks は、クローン dir の書きかけの pack（objects/pack/tmp_*）のパスを返す。
func partialPacks(dir string) []string {
	names, _ := filepath.Glob(filepath.Join(dir, "objects", "pack", "tmp_*")) // Glob がエラーを返すのは、パターンの書き方が正しくないときだけ
	return names
}

// removeLeftovers は、クローン dir の書きかけの pack のうち、パスと最後に書かれた時刻を渡すと leftover が true を返すものを消す。消せなくても
// 取り込みの結果は変わらないので、エラーにしない。
func removeLeftovers(dir string, leftover func(name string, written time.Time) bool) {
	for _, name := range partialPacks(dir) {
		if fi, err := os.Lstat(name); err == nil && fi.Mode().IsRegular() && leftover(name, fi.ModTime()) {
			_ = os.Remove(name)
		}
	}
}

// progressLine は、git の進み具合の行（例: Receiving objects:  45% (835493/1856651), 612.31 MiB | 5.20 MiB/s）。リモートの
// リポジトリ側の進み具合には、先頭に remote: が付く。
var progressLine = regexp.MustCompile(`^(remote: )?([A-Z][a-z]+(?: [a-z]+)*): +(?:(\d+)% \(\d+/\d+\)|\d+)(?:,.*)?$`)

// localPhases は、このマシンの git が出す進み具合の名前と、そのとき git がしていることの対応。
var localPhases = map[string]domain.CommandPhase{
	"Receiving objects": domain.PhaseReceiving,
	"Unpacking objects": domain.PhaseReceiving, // 小さな取り込みでは、受信しながら展開する
	"Resolving deltas":  domain.PhaseResolving,
}

// parseFetchLine は、git fetch の標準エラー出力の1行を読む。overwritten は、次の出力で上書きされる行（CR で終わる行）なら true。空の行、
// 取り込み元の URL の行、取り込めたブランチとタグの行では、ok に false を返す。
func parseFetchLine(text string, overwritten bool) (o domain.CommandOutput, ok bool) {
	text = strings.TrimRight(text, " ")
	if text == "" || strings.HasPrefix(text, "From ") || strings.HasPrefix(text, " ") && !strings.HasPrefix(text, " ! ") {
		return domain.CommandOutput{}, false
	}
	o = domain.CommandOutput{Text: text, Transient: overwritten}
	m := progressLine.FindStringSubmatch(text)
	if m == nil {
		return o, true
	}
	if o.Phase = localPhases[m[2]]; m[1] != "" {
		o.Phase = domain.PhasePreparing
	}
	if n, err := strconv.Atoi(m[3]); err == nil {
		o.Percent = &n
	}
	return o, true
}

// lineWriter は、書き込まれた文字列を CR、LF、CRLF で行に分け、1行ずつ line に渡す。CR だけで終わる行では overwritten を true にする。ssh は
// エラーの行を CRLF で終えるので、CRLF で終わる行は上書きされる行とみなさない。
type lineWriter struct {
	line func(text string, overwritten bool)
	rest []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.rest = append(w.rest, p...)
	for {
		i := bytes.IndexAny(w.rest, "\r\n")
		if i < 0 || w.rest[i] == '\r' && i == len(w.rest)-1 { // CR のあとに LF が続くかは、次に書き込まれるまで分からない
			return len(p), nil
		}
		text, next := string(w.rest[:i]), i+1
		if w.rest[i] == '\r' && w.rest[next] == '\n' {
			next++
		}
		w.line(text, next == i+1 && w.rest[i] == '\r')
		w.rest = w.rest[next:]
	}
}

// flush は、改行で終わらない最後の行を line に渡す。
func (w *lineWriter) flush() {
	if len(w.rest) > 0 {
		text, overwritten := strings.CutSuffix(string(w.rest), "\r")
		w.line(text, overwritten)
		w.rest = nil
	}
}
