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
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// StallTimeout は、http と https の取り込みで、何も届かないまま待つ長さ。過ぎたら git が取り込みを失敗にする。次の取り込みは届いた分を
// 使わずに最初からになるので、少しのあいだ途切れただけでは失敗にしない長さにする。
const StallTimeout = 2 * time.Minute

// leftoverAge は、書きかけのまま更新されなくなってから、この長さがたった pack を、途中で終わった取り込みの残りとみなす。取り込みの
// あとに git が裏で動かす gc が書いている途中のものを、消さないため。
const leftoverAge = 10 * time.Minute

// Fetch は、クローン dir に、location の refspecs を取り込む（git fetch）。出力は、届くたびに report に渡す。取り込んだブランチと
// タグの1つずつの行は、多いので渡さない。http と https で StallTimeout のあいだ何も届かなければ失敗にする。途中で終わった取り込みの残り
// （kubernetes では 1 GB を超える）は、失敗したときと、次に取り込む前に消す。失敗したときの error は、Git と同じ *Error で、進み具合を
// 除いた標準エラー出力を含む。
func Fetch(ctx context.Context, dir, location string, report func(domain.CommandOutput), refspecs ...string) error {
	return fetch(ctx, dir, location, StallTimeout, report, refspecs...)
}

func fetch(ctx context.Context, dir, location string, stall time.Duration, report func(domain.CommandOutput), refspecs ...string) error {
	// --quiet を付けると、--progress があっても git は受信と展開の進み具合を書かない。location は「--」のあとに置き、オプションとして
	// 解釈されないようにする。
	args := append([]string{"fetch", "--progress", "--force", "--no-write-fetch-head", "--", location}, refspecs...)
	cmd := Command(ctx, dir, args...)
	// 平均の速さが、この秒数のあいだ 1 バイト/秒を下回り続けたら失敗にする（git-config の http.lowSpeedLimit と http.lowSpeedTime）。
	cmd.Env = append(cmd.Env, "GIT_HTTP_LOW_SPEED_LIMIT=1", "GIT_HTTP_LOW_SPEED_TIME="+strconv.Itoa(int(stall.Seconds())))
	// ctx が終わって git を止めても、通信している子（git-remote-https）が出力のパイプを持って残るので、待つのをやめる。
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
	if err == nil || errors.Is(err, exec.ErrWaitDelay) { // 取り込みは終わり、残った子を待つのをやめただけ
		return nil
	}
	removeLeftovers(dir, func(name string, _ time.Time) bool { return !slices.Contains(others, name) })
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &Error{Args: args, Err: err, Stderr: strings.Join(messages, "\n")}
}

// partialPacks は、クローン dir の書きかけの pack（objects/pack/tmp_*）のパスを返す。
func partialPacks(dir string) []string {
	names, _ := filepath.Glob(filepath.Join(dir, "objects", "pack", "tmp_*")) // エラーになるのは、パターンの誤りだけ
	return names
}

// removeLeftovers は、クローン dir の書きかけの pack のうち、パスと最後に書いた時刻が leftover に当たるものを消す。残っても取り込みの
// 結果は変わらないので、消せなくても続ける。
func removeLeftovers(dir string, leftover func(name string, written time.Time) bool) {
	for _, name := range partialPacks(dir) {
		if fi, err := os.Lstat(name); err == nil && fi.Mode().IsRegular() && leftover(name, fi.ModTime()) {
			_ = os.Remove(name)
		}
	}
}

// progressLine は、git の進み具合の行（例: Receiving objects:  45% (835493/1856651), 612.31 MiB | 5.20 MiB/s）。リモートの
// リポジトリの進み具合は、前に remote: が付く。
var progressLine = regexp.MustCompile(`^(remote: )?([A-Z][a-z]+(?: [a-z]+)*): +(?:(\d+)% \(\d+/\d+\)|\d+)(?:,.*)?$`)

// localPhases は、手元の git の進み具合の名前が表すこと。
var localPhases = map[string]domain.CommandPhase{
	"Receiving objects": domain.PhaseReceiving,
	"Unpacking objects": domain.PhaseReceiving, // 小さな取り込みでは、受信しながら展開する
	"Resolving deltas":  domain.PhaseResolving,
}

// parseFetchLine は、git fetch の標準エラー出力の1行を読む。overwritten は、次の出力で書き換わる行（CR で終わる行）か。空の行と、
// 取り込み元と取り込んだブランチとタグの行（失敗したものを除く）では ok が false。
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

// lineWriter は、書き込まれたものを CR、LF、CRLF で行に分け、line に渡す。overwritten は、CR だけで終わる行か（ssh は、エラーの行を
// CRLF で終える）。
type lineWriter struct {
	line func(text string, overwritten bool)
	rest []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.rest = append(w.rest, p...)
	for {
		i := bytes.IndexAny(w.rest, "\r\n")
		if i < 0 || w.rest[i] == '\r' && i == len(w.rest)-1 { // 次に LF が続くかは、次の書き込みで分かる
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

// flush は、改行のない最後の行を渡す。
func (w *lineWriter) flush() {
	if len(w.rest) > 0 {
		text, overwritten := strings.CutSuffix(string(w.rest), "\r")
		w.line(text, overwritten)
		w.rest = nil
	}
}
