// Package forkcapture は、Box の中の port.Captures の本物の実装。詳しく記録する関数の入口で当たったスレッドだけを
// 止めてスナップショット（子のプロセス）を作らせ（Forker、forksnap のヘルパー）、スナップショットのコアダンプを取り（Dumper、gcore）、
// zstd で縮めてデータディレクトリに置き、開くときに伸ばして Delve で読む（DumpOpener）
// （docs/decisions/0019-detailed-functions.md の案G、docs/experiments/0024-detail-cost.md の「スナップショットのコアダンプの大きさと圧縮」）。
//
// スナップショットの目録の正はデータディレクトリのファイルで、エージェントを起動し直しても一覧に残る。スナップショットにはプロセスのメモリの
// 中身（鍵やトークン）が入るので、ファイルは所有者だけが読める権限（0600、ディレクトリは 0700）にする。
//
// コアダンプは1つずつ取る（同時に取ると Lease の間隔が延びる。実験 0024）。取っているあいだに来た当たりは、
// 決まった数まで待たせ、それを超えたらスナップショットを捨てて domain.CaptureBusy で知らせる。当たったスレッドは、スナップショットを
// 作ったところで動き出しているので、待たせても止めない。
package forkcapture

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Forker は、プロセスにアタッチして、関数の入口に当たったときにスナップショットを作らせる（forksnap のヘルパー）。
type Forker interface {
	// Fork は p にアタッチする。p がなければ domain.ErrNotFound を返す。
	Fork(ctx context.Context, p domain.Process) (ForkSession, error)
}

// ForkSession は、1つのプロセスへのアタッチ。
type ForkSession interface {
	// SetFunctions はスナップショットを取る関数を置き換える（forksnap.Session.SetFunctions と同じ決まり。Limit はアタッチのあいだ
	// 続けて数える）。プロセスにない関数があれば domain.ErrNotFound を返し、前のまま続ける。空なら何も取らない。
	SetFunctions(ctx context.Context, targets []forksnap.Target) error
	// Hits は、入口に当たるたびに1つ届く。プロセスが終わるか、ヘルパーが思いがけず終わるか、Close すると閉じる。閉じたときには、
	// ptrace はもう外れている。
	Hits() <-chan forksnap.Hit
	// Err は、Hits が閉じたあとに、Close で頼まないのに終わった理由を返す（forksnap.HelperSession.Err と同じ決まり）。
	Err() error
	// Close は int3 を元に戻して外す。
	Close(ctx context.Context) error
}

// Dumper は、止まっているスナップショットのコアダンプを core に書く（procdump.Dumper の Dump）。
type Dumper interface {
	Dump(ctx context.Context, pid int, core string) error
}

// Config は Captures の設定。
type Config struct {
	// Dir はスナップショットを置くディレクトリ（コンテナのデータディレクトリの中）。なければ作る。
	Dir string
	// Forker、Dumper、Opener は必須。
	Forker Forker
	Dumper Dumper
	Opener agent.DumpOpener
	// Discard はスナップショット（子のプロセス）を捨てる（kill して回収する）。nil なら Kill（Linux でだけ使える）。
	Discard func(pid int) error
	// Pending は、コアダンプを取っているあいだに待たせておく当たりの数。0 なら DefaultPending。
	Pending int
	// Now は時刻を返す。nil なら time.Now。
	Now func() time.Time
	// OnError は、呼び出し側に返さないエラー（前のエージェントが残したファイルを消せなかったこと、前に取ったものの
	// バイナリを残せなかったこと（目録を読めないことを含む）、止めようとしたヘルパーがもう思いがけず終わっていたこと）を受け取る。nil なら捨てる。
	OnError func(error)
}

// DefaultPending は Config.Pending のデフォルト。
const DefaultPending = 4

// Captures は port.Captures を満たす。
type Captures struct {
	cfg Config

	mu       sync.Mutex
	sessions map[int]*session
	seq      int
}

var _ port.Captures = (*Captures)(nil)

// New は Captures を返す。Dir を作り、前のエージェントが片付けずに終わって残したファイルを消し、前に取った
// スナップショットのうち、バイナリをまだ残していないものに残す（keepMissingBinaries）。
func New(cfg Config) (*Captures, error) {
	if cfg.Forker == nil || cfg.Dumper == nil || cfg.Opener == nil {
		return nil, fmt.Errorf("forkcapture: Forker, Dumper and Opener are required: %w", domain.ErrInvalidArgument)
	}
	if cfg.Discard == nil {
		cfg.Discard = Kill
	}
	if cfg.Pending <= 0 {
		cfg.Pending = DefaultPending
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
		return nil, fmt.Errorf("forkcapture: %w", err)
	}
	c := &Captures{cfg: cfg, sessions: map[int]*session{}}
	c.report(errors.Join(removeLeftovers(cfg.Dir), c.keepMissingBinaries()))
	return c, nil
}

// report は、呼び出し側に返さないエラー err を、あれば Config.OnError に渡す。
func (c *Captures) report(err error) {
	if err != nil && c.cfg.OnError != nil {
		c.cfg.OnError(err)
	}
}

// Capture は port.Capturer を満たす。
func (c *Captures) Capture(ctx context.Context, p domain.Process) (port.CaptureSession, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.sessions[p.PID]; ok {
		return nil, fmt.Errorf("forkcapture: %s (PID %d) is already attached: %w", p.Component, p.PID, domain.ErrAlreadyExists)
	}
	fs, err := c.cfg.Forker.Fork(ctx, p)
	if err != nil {
		return nil, err
	}
	s := newSession(c, p, fs)
	c.sessions[p.PID] = s
	return s, nil
}

// CapturePaused は、p に止めた状態でアタッチする（Delve が付いていて ptrace を使えないあいだ）。ヘルパーは
// session の Resume で付ける。止めたことは domain.CapturePaused で知らせる。
func (c *Captures) CapturePaused(_ context.Context, p domain.Process) (port.CaptureSession, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.sessions[p.PID]; ok {
		return nil, fmt.Errorf("forkcapture: %s (PID %d) is already attached: %w", p.Component, p.PID, domain.ErrAlreadyExists)
	}
	s := newSession(c, p, nil)
	c.sessions[p.PID] = s
	return s, nil
}

// newID は、コンポーネントの名前と時刻と通し番号からスナップショットの ID を作る。コンポーネントの名前を入れるので、Box を
// またいで同じ ID にならない。
func (c *Captures) newID(component domain.ComponentName, at time.Time) domain.CaptureID {
	c.mu.Lock()
	c.seq++
	n := c.seq
	c.mu.Unlock()
	return domain.CaptureID(fmt.Sprintf("%s-%d-%d", component, at.UnixNano(), n))
}

// parseID は、newID が作った ID から、コンポーネントの名前と時刻を返す。newID の形でなければ false を返す。
func parseID(id domain.CaptureID) (domain.ComponentName, time.Time, bool) {
	parts := strings.Split(string(id), "-")
	if len(parts) < 3 {
		return "", time.Time{}, false
	}
	n := len(parts)
	component := strings.Join(parts[:n-2], "-")
	at, atErr := strconv.ParseInt(parts[n-2], 10, 64)
	_, seqErr := strconv.Atoi(parts[n-1])
	if component == "" || atErr != nil || seqErr != nil {
		return "", time.Time{}, false
	}
	return domain.ComponentName(component), time.Unix(0, at), true
}

// detach は、終わったアタッチを外す（同じプロセスにもう一度アタッチできるように）。
func (c *Captures) detach(s *session) {
	c.mu.Lock()
	if c.sessions[s.process.PID] == s {
		delete(c.sessions, s.process.PID)
	}
	c.mu.Unlock()
}
