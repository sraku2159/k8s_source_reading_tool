package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// DefaultMaxFreeze は、スナップショットのために止めたプロセスを、動かす指示がなくても動かすまでの長さのデフォルト。
// バックエンドが止めたあとに落ちても、クラスタを止めたままにしない（リースが切れる前に動かす。0005、実験 0010 では
// 全体を止めたのは 0.7 秒）。
const DefaultMaxFreeze = 30 * time.Second

// Dumper は、Box の中のプロセスを止め、コアダンプを取り、動かす（0011 の「決めたこと」の1、実験 0010 の SIGSTOP と
// gcore）。
type Dumper interface {
	// Freeze は pids をすべて止める。1つでも止められなければエラーを返す（止めた分は呼び出し側が Thaw で動かす）。
	Freeze(ctx context.Context, pids []int) error
	// Dump は、止めている pid のコアダンプを core のファイルに書く。
	Dump(ctx context.Context, pid int, core string) error
	// Thaw は pids をすべて動かす。動いているものや、もうないものは飛ばす。
	Thaw(ctx context.Context, pids []int) error
}

// DumpHolder は、デバッガを付けたままコアダンプを取れる port.DebugSession（delve のアタッチ）。ptrace は1つのプロセスに1つなので、
// デバッガを付けたプロセスには gcore（Dumper）が付かない。エージェントは、ブレークポイントを外さずに済むように、付けているデバッガに
// 止めさせ、取らせる。
type DumpHolder interface {
	port.DebugSession
	// HoldForDump は対象を止めたままにし、コアダンプを core に書く dump と、元に戻す release を返す。release のあと、動いていた
	// 対象は動き、ブレークポイントで止まっていた対象は止まったままになる。止まった通知（Stopped）は出さない。
	HoldForDump(ctx context.Context) (dump func(ctx context.Context, core string) error, release func(), err error)
}

// DumpOpener は、Box の中のダンプを、ダンプを取ったプロセスのバイナリと一緒に開く（0011 の「決めたこと」の2、dlv core）。
type DumpOpener interface {
	OpenDump(ctx context.Context, core, binary string) (port.SnapshotView, error)
}

// SnapshotConfig は、Box の中のスナップショットの設定。
type SnapshotConfig struct {
	// Dir は、ダンプを置くディレクトリ（Box を作り直しても残るデータディレクトリの中、絶対パス）。0700 で作る。
	// <Dir>/<スナップショットの ID>/<コンポーネント>.core と、ダンプを取ったときのバイナリの複製
	// <コンポーネント>.bin と、目録 snapshot.json（snapshotlist.go）を置く。Dumper があれば必須。書き終える前の一時的なものは、
	// どれも . で始まる名前にする。前のエージェントが残した分は、New で消す（removeUnfinished）。
	Dir string
	// Dumper は、止めてダンプを取る実装。nil なら、スナップショットの操作に domain.ErrNotReady を返す。
	Dumper Dumper
	// Opener は、ダンプを開く実装。nil なら OpenSnapshot に domain.ErrNotReady を返す。
	Opener DumpOpener
	// MaxFreeze は、止めたプロセスを自動で動かすまでの長さ。0 なら DefaultMaxFreeze。
	MaxFreeze time.Duration
	// ViewIdle は、開いたダンプ（OpenSnapshot と OpenCapture）を、読む操作が来ないまま開いておく長さ。0 なら DefaultViewIdle。
	ViewIdle time.Duration
}

// SnapshotViewID は、エージェントの中の開いたダンプ（port.SnapshotView）を指す。
type SnapshotViewID string

// SnapshotAPI は、Box の中のスナップショットの操作。バックエンドは、すべての Box で FreezeForSnapshot してから、
// 各プロセスを DumpForSnapshot し、すべての Box で ThawAfterSnapshot する（port.Snapshotter.Take の「すべて止めてから
// ダンプを取る」を、Box をまたいで満たすため）。
//
// ID とコンポーネントの名前は、ファイルの名前に使うので、1つのパスの要素（区切り、. と .. を含まない）でなければ
// domain.ErrInvalidArgument を返す。
type SnapshotAPI interface {
	// FreezeForSnapshot は、エージェントが起動した processes をすべて止める。止められるのは一度に1組で、止めている
	// あいだは domain.ErrAlreadyExists を返す。止めたプロセスは、ThawAfterSnapshot を呼ばなくても、MaxFreeze が
	// 過ぎたら動かす。
	FreezeForSnapshot(ctx context.Context, processes []domain.Process) error
	// DumpForSnapshot は、止めている p のダンプを、スナップショット id の中に取り、そのときのバイナリを隣に
	// 複製する。止めていないプロセスには domain.ErrNotReady、同じ id の同じコンポーネントがあれば
	// domain.ErrAlreadyExists を返す。
	DumpForSnapshot(ctx context.Context, id domain.SnapshotID, p domain.Process) (domain.ComponentDump, error)
	// ThawAfterSnapshot は、止めているプロセスを動かす。止めていなければ何もしない。
	ThawAfterSnapshot(ctx context.Context) error
	// RecordSnapshot は、取り終えたスナップショット snap の目録を、この Box のダンプの隣に残す。バックエンドを起動し直しても
	// 一覧に出せるようにするため。この Box にダンプがなければ domain.ErrNotFound を返す。
	RecordSnapshot(ctx context.Context, snap domain.Snapshot) error
	// ListSnapshots は、この Box に残っているスナップショットを、ID の順に返す。目録のないものも返す。
	ListSnapshots(ctx context.Context) ([]StoredSnapshot, error)
	// DeleteSnapshot は、スナップショット id のこの Box のダンプを消す。なければ domain.ErrNotFound を返す。
	DeleteSnapshot(ctx context.Context, id domain.SnapshotID) error

	// OpenSnapshot は、スナップショット id の component のダンプを開き、その ID を返す。ダンプがなければ
	// domain.ErrNotFound を返す。
	OpenSnapshot(ctx context.Context, id domain.SnapshotID, component domain.ComponentName) (SnapshotViewID, error)
	// SnapshotViewAPI は、開いたダンプを読む操作。
	SnapshotViewAPI
}

// SnapshotViewAPI は、エージェントが開いたダンプ（OpenSnapshot か OpenCapture が返した ID）を読む操作。読む操作が
// SnapshotConfig.ViewIdle のあいだ来なければ、エージェントが閉じる（バックエンドが閉じずにいなくなっても残さない）。
type SnapshotViewAPI interface {
	// SnapshotGoroutines、SnapshotStack、SnapshotLoadValue は port.SnapshotView の同じ名前の操作。開いていない ID
	// （閉じたもの、エージェントが閉じたもの、エージェントを起動し直す前のもの）には、port.SnapshotView の閉じたあとと
	// 同じ domain.ErrNotReady を返す。呼ぶ側は開き直せる。
	SnapshotGoroutines(ctx context.Context, id SnapshotViewID) ([]domain.Goroutine, error)
	SnapshotStack(ctx context.Context, id SnapshotViewID, g domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error)
	SnapshotLoadValue(ctx context.Context, id SnapshotViewID, ref domain.ValueRef) (domain.Value, error)
	// CloseSnapshot は port.SnapshotView.Close をして、ID を忘れる。開いていない ID には domain.ErrNotFound を返す。
	CloseSnapshot(ctx context.Context, id SnapshotViewID) error
}

var _ SnapshotAPI = (*Agent)(nil)

// snapshots は、Box の中のスナップショットの状態。
type snapshots struct {
	cfg SnapshotConfig

	mu sync.Mutex
	// now は、いま止めている1組。nil なら止めていない。中身は mu を持って読み書きする。
	now *freeze
	// views は、開いたダンプ（スナップショットと、詳しく記録する関数のスナップショット）。mu とは別の鍵で守る。
	views *openViews
	// thawed は、止めていたプロセスを動かしたあとに、その PID で呼ぶ（止めていたスナップショットを取る仕組みの再開）。
	// nil なら呼ばない。
	thawed func(ctx context.Context, pids []int) error
}

// freeze は、FreezeForSnapshot の1回で止めた1組。途中で MaxFreeze が過ぎて次の1組が始まっていても見分けられるように、1回ごとに
// 別のものを作り、同じものかをポインタで比べる。
type freeze struct {
	// processes は止めているプロセス（コンポーネントから）。
	processes map[domain.ComponentName]domain.Process
	// holds は、processes のうち、付けているデバッガに止めさせたもの（PID から）。ほかは Dumper で止める。
	holds map[int]debugHold
	// timer は、止めたプロセスを自動で動かす。
	timer *time.Timer
}

// debugHold は、デバッガに止めさせたプロセスの、ダンプの取り方と戻し方（DumpHolder.HoldForDump）。
type debugHold struct {
	dump    func(ctx context.Context, core string) error
	release func()
}

// newSnapshots は snapshots を返す。onError は、使われないダンプを閉じるときと、前のエージェントが残したものを消すときのエラーを
// 受け取る（nil なら捨てる）。
func newSnapshots(cfg SnapshotConfig, onError func(error)) (*snapshots, error) {
	if cfg.Dumper != nil && !filepath.IsAbs(cfg.Dir) {
		return nil, fmt.Errorf("agent: snapshot directory %q is not an absolute path: %w", cfg.Dir, domain.ErrInvalidArgument)
	}
	if cfg.MaxFreeze <= 0 {
		cfg.MaxFreeze = DefaultMaxFreeze
	}
	if cfg.Dumper != nil {
		if err := removeUnfinished(cfg.Dir); err != nil && onError != nil {
			onError(err)
		}
	}
	return &snapshots{cfg: cfg, views: newOpenViews(cfg.ViewIdle, onError)}, nil
}

// pathElement は、s が1つのパスの要素として使えるかを確かめる。
func pathElement(kind, s string) error {
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `/\`) || strings.ContainsRune(s, 0) {
		return fmt.Errorf("agent: %s %q cannot be a file name: %w", kind, s, domain.ErrInvalidArgument)
	}
	return nil
}

func (s *snapshots) ready() error {
	if s.cfg.Dumper == nil {
		return fmt.Errorf("agent: no snapshots in this box: %w", domain.ErrNotReady)
	}
	return nil
}

func (s *snapshots) dir(id domain.SnapshotID) (string, error) {
	if err := pathElement("snapshot ID", string(id)); err != nil {
		return "", err
	}
	return filepath.Join(s.cfg.Dir, string(id)), nil
}

func pids(ps map[domain.ComponentName]domain.Process) []int {
	out := make([]int, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.PID)
	}
	slices.Sort(out)
	return out
}

// thaw は、止めているプロセスを動かし、止めていない状態に戻す。
func (s *snapshots) thaw(ctx context.Context) error {
	s.mu.Lock()
	f := s.now
	s.reset()
	s.mu.Unlock()
	return s.resume(ctx, f)
}

// thawOnly は、いま止めているのが f のときだけ thaw する。もう動かしていれば、次の1組を止めていても、何もしない。
func (s *snapshots) thawOnly(ctx context.Context, f *freeze) error {
	s.mu.Lock()
	if s.now != f {
		s.mu.Unlock()
		return nil
	}
	s.reset()
	s.mu.Unlock()
	return s.resume(ctx, f)
}

// resume は、f のプロセスを動かす。f が nil なら何もしない。
func (s *snapshots) resume(ctx context.Context, f *freeze) error {
	if f == nil {
		return nil
	}
	for _, h := range f.holds {
		h.release()
	}
	var err error
	if own := withoutHolds(pids(f.processes), f.holds); len(own) > 0 {
		err = s.cfg.Dumper.Thaw(ctx, own)
	}
	if s.thawed != nil {
		err = errors.Join(err, s.thawed(ctx, pids(f.processes)))
	}
	return err
}

// reset は、止めていない状態に戻す（プロセスは動かさない）。mu を持って呼ぶ。
func (s *snapshots) reset() {
	if s.now != nil {
		s.now.timer.Stop()
		s.now = nil
	}
}

// withoutHolds は、pids のうち、デバッガに止めさせたもの（holds）を除いたものを返す。
func withoutHolds(pids []int, holds map[int]debugHold) []int {
	return slices.DeleteFunc(slices.Clone(pids), func(pid int) bool { _, held := holds[pid]; return held })
}

// cancelFreeze は、f のプロセスを止める前に止めるのをやめ、止めていない状態に戻す（Dumper.Thaw は呼ばない）。
func (s *snapshots) cancelFreeze(f *freeze) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.now == f {
		s.reset()
	}
}

// isFrozen は、プロセス pid をスナップショットのために止めているかを返す。
func (s *snapshots) isFrozen(pid int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.now == nil {
		return false
	}
	for _, p := range s.now.processes {
		if p.PID == pid {
			return true
		}
	}
	return false
}

func (s *snapshots) close(ctx context.Context) error {
	var errs []error
	if s.cfg.Dumper != nil {
		errs = append(errs, s.thaw(ctx))
	}
	return errors.Join(append(errs, s.views.closeAll(ctx))...)
}

// FreezeForSnapshot は SnapshotAPI を満たす。gcore はプロセスに ptrace を付けるので、止める前に、同じプロセスの
// スナップショットを取る仕組みを止め（PausableCaptures）、プロセスを動かしたら再開する（デバッガを付けていなければ）。
// デバッガを付けているプロセスは、そのデバッガに止めさせる（DumpHolder）。
func (a *Agent) FreezeForSnapshot(ctx context.Context, processes []domain.Process) error {
	s := a.snap
	if err := s.ready(); err != nil {
		return err
	}
	if len(processes) == 0 {
		return fmt.Errorf("agent: no processes to freeze: %w", domain.ErrInvalidArgument)
	}
	targets := map[domain.ComponentName]domain.Process{}
	for _, p := range processes {
		if _, dup := targets[p.Component]; dup {
			return fmt.Errorf("agent: %s is listed twice: %w", p.Component, domain.ErrInvalidArgument)
		}
		started, err := a.attachable(ctx, p)
		if err != nil {
			return err
		}
		targets[p.Component] = started
	}
	f, err := a.holdForSnapshot(ctx, targets)
	if err != nil {
		return err
	}
	// デバッガが止めるのは時間がかかりうるので、先に止める（すべてを同じ瞬間に近づける）。
	if err = a.holdDebugged(ctx, f); err == nil {
		err = s.freezeOthers(ctx, f)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("agent: freeze: %w", err), s.thawOnly(context.WithoutCancel(ctx), f))
	}
	return nil
}

// errThawed は、止めている途中で MaxFreeze が過ぎ、動かしてしまったこと。
var errThawed = fmt.Errorf("the processes were thawed while they were being stopped: %w", domain.ErrNotReady)

// freezeOthers は、f のうちデバッガに止めさせていないものを Dumper で止める。動かしたあとに止めて、止まったまま残さないよう、
// f をまだ止めているかを見てから止め終えるまで、mu を持つ。
func (s *snapshots) freezeOthers(ctx context.Context, f *freeze) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.now != f {
		return errThawed
	}
	if own := withoutHolds(pids(f.processes), f.holds); len(own) > 0 {
		return s.cfg.Dumper.Freeze(ctx, own)
	}
	return nil
}

// holdDebugged は、f のうちデバッガを付けているものを、そのデバッガに止めさせる。止めたものは f.holds に入れ、thaw で戻す。
func (a *Agent) holdDebugged(ctx context.Context, f *freeze) error {
	for _, p := range f.processes {
		sessions := a.debugs.filter(func(e debugEntry) bool { return e.pid == p.PID })
		if len(sessions) == 0 {
			continue
		}
		// ptrace は1つのプロセスに1つなので、付いているデバッガも1つ。
		h, ok := sessions[0].session.(DumpHolder)
		if !ok {
			return fmt.Errorf("the debugger of %s cannot take a dump: %w", p.Component, domain.ErrDebuggerAttached)
		}
		dump, release, err := h.HoldForDump(ctx)
		if err != nil {
			return fmt.Errorf("stop %s with its debugger: %w", p.Component, err)
		}
		if !a.snap.keepHold(f, p.PID, debugHold{dump: dump, release: release}) {
			release()
			return errThawed
		}
	}
	return nil
}

// keepHold は、f のうちデバッガに止めさせた pid の戻し方を覚える。もう f を止めていなければ（MaxFreeze が過ぎた。次の1組を止めて
// いることもある）、覚えずに false を返す。
func (s *snapshots) keepHold(f *freeze, pid int, h debugHold) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.now != f {
		return false
	}
	f.holds[pid] = h
	return true
}

// holdForSnapshot は、targets を止めている状態にし、同じプロセスのスナップショットを取る仕組みを止める。止めて
// いれば domain.ErrAlreadyExists を返す。デバッガの付け外しと、スナップショットを取る仕組みのアタッチとは1つずつ行う。
func (a *Agent) holdForSnapshot(ctx context.Context, targets map[domain.ComponentName]domain.Process) (*freeze, error) {
	s := a.snap
	a.ptrace.Lock()
	defer a.ptrace.Unlock()
	s.mu.Lock()
	if s.now != nil {
		s.mu.Unlock()
		return nil, fmt.Errorf("agent: processes are already frozen for a snapshot: %w", domain.ErrAlreadyExists)
	}
	f := &freeze{processes: targets, holds: map[int]debugHold{}}
	// 指示が来なくても、MaxFreeze が過ぎたら動かす。
	f.timer = time.AfterFunc(s.cfg.MaxFreeze, func() { _ = s.thawOnly(context.Background(), f) })
	s.now = f
	s.mu.Unlock()
	for i, pid := range pids(targets) {
		if err := a.caps.pause(ctx, pid); err != nil {
			s.cancelFreeze(f)
			for _, done := range pids(targets)[:i] {
				err = errors.Join(err, a.resumeCapturesLocked(ctx, done))
			}
			return nil, err
		}
	}
	return f, nil
}

// resumeCaptures は、pids のうち、デバッガを付けておらず止めてもいないプロセスの、スナップショットを取る仕組みを
// 再開する（snapshots.thawed）。
func (a *Agent) resumeCaptures(ctx context.Context, pids []int) error {
	a.ptrace.Lock()
	defer a.ptrace.Unlock()
	var errs []error
	for _, pid := range pids {
		errs = append(errs, a.resumeCapturesLocked(ctx, pid))
	}
	return errors.Join(errs...)
}

// resumeCapturesLocked は、プロセス pid にほかの ptrace（デバッガ、gcore）を付けていなければ、スナップショットを
// 取る仕組みを再開する。a.ptrace を持って呼ぶ。
func (a *Agent) resumeCapturesLocked(ctx context.Context, pid int) error {
	if a.ptraceInUse(pid) {
		return nil
	}
	return a.caps.resume(ctx, pid)
}

// ptraceInUse は、プロセス pid に、スナップショットを取る仕組みのほかに ptrace を付けうるもの（デバッガ、
// スナップショットのための gcore）があるかを返す。
func (a *Agent) ptraceInUse(pid int) bool {
	return a.debugging(pid) || a.snap.isFrozen(pid)
}

// ThawAfterSnapshot は SnapshotAPI を満たす。
func (a *Agent) ThawAfterSnapshot(ctx context.Context) error {
	if err := a.snap.ready(); err != nil {
		return err
	}
	return a.snap.thaw(ctx)
}

// DumpForSnapshot は SnapshotAPI を満たす。
func (a *Agent) DumpForSnapshot(ctx context.Context, id domain.SnapshotID, p domain.Process) (domain.ComponentDump, error) {
	s := a.snap
	if err := s.ready(); err != nil {
		return domain.ComponentDump{}, err
	}
	dir, err := s.dir(id)
	if err != nil {
		return domain.ComponentDump{}, err
	}
	if err := pathElement("component", string(p.Component)); err != nil {
		return domain.ComponentDump{}, err
	}
	if err := a.check(p.Component); err != nil {
		return domain.ComponentDump{}, err
	}
	s.mu.Lock()
	var frozen domain.Process
	ok := false
	dump := func(ctx context.Context, core string) error { return s.cfg.Dumper.Dump(ctx, p.PID, core) }
	if s.now != nil {
		frozen, ok = s.now.processes[p.Component]
		if h, held := s.now.holds[p.PID]; held {
			dump = h.dump
		}
	}
	s.mu.Unlock()
	if !ok || frozen.PID != p.PID {
		return domain.ComponentDump{}, fmt.Errorf("agent: process %d of %s is not frozen for a snapshot: %w", p.PID, p.Component, domain.ErrNotReady)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return domain.ComponentDump{}, fmt.Errorf("agent: snapshot directory: %w", err)
	}
	core := filepath.Join(dir, string(p.Component)+coreSuffix)
	if _, err := os.Lstat(core); err == nil {
		return domain.ComponentDump{}, fmt.Errorf("agent: snapshot %s already has %s: %w", id, p.Component, domain.ErrAlreadyExists)
	}
	// 途中で強制終了しても次のエージェントが消せるよう（removeUnfinished）、どの取り方でも、. で始まるディレクトリの中に書いてから移す。
	tmp, err := os.MkdirTemp(dir, ".dump-")
	if err != nil {
		return domain.ComponentDump{}, fmt.Errorf("agent: snapshot directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	unfinished := filepath.Join(tmp, filepath.Base(core))
	if err := dump(ctx, unfinished); err != nil {
		return domain.ComponentDump{}, fmt.Errorf("agent: dump %s: %w", p.Component, err)
	}
	// 呼び出し側の BinaryPath ではなく、起動したときの値を使う（attachable と同じ理由）。
	bin := filepath.Join(dir, string(p.Component)+binSuffix)
	if err := KeepBinary(frozen.BinaryPath, bin); err != nil {
		return domain.ComponentDump{}, fmt.Errorf("agent: copy the binary of %s: %w", p.Component, err)
	}
	if err := os.Rename(unfinished, core); err != nil {
		_ = os.Remove(bin)
		return domain.ComponentDump{}, fmt.Errorf("agent: keep the dump of %s: %w", p.Component, err)
	}
	info, err := os.Stat(core)
	if err != nil {
		return domain.ComponentDump{}, fmt.Errorf("agent: dump %s: %w", p.Component, err)
	}
	return domain.ComponentDump{Component: p.Component, PID: frozen.PID, Size: info.Size(), DiskUsage: DiskUsage(info)}, nil
}

// KeepBinary は、ダンプを開くときに使うバイナリ src を、dst にハードリンクで残す（keepBinary）。
func KeepBinary(src, dst string) error { return keepBinary(os.Link, src, dst) }

// keepBinary は、ダンプを開くときに使うバイナリ src を dst に残す。まず link でハードリンクを張り、張れなければ
// （ファイルシステムが違うなど）複製する。ハードリンクはファイルの中身を読まないので、止めているあいだの時間を
// 延ばさず、同じバイナリを何度スナップショットに残してもディスクを使わない（実験 0016、#231）。動いている
// プロセスのバイナリは書き換えられない（domain.Process.BinaryPath）ので、リンクの先の中身は起動したときのまま。
func keepBinary(link func(oldname, newname string) error, src, dst string) error {
	if err := link(src, dst); err == nil {
		return nil
	}
	return copyFile(src, dst)
}

// copyFile は src を dst に、所有者だけが読める権限で複製する。
func copyFile(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(dst)
		}
	}()
	_, err = io.Copy(out, in)
	return err
}

// DeleteSnapshot は SnapshotAPI を満たす。
func (a *Agent) DeleteSnapshot(_ context.Context, id domain.SnapshotID) error {
	s := a.snap
	if err := s.ready(); err != nil {
		return err
	}
	dir, err := s.dir(id)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("agent: snapshot %s: %w", id, domain.ErrNotFound)
	}
	return os.RemoveAll(dir)
}

// OpenSnapshot は SnapshotAPI を満たす。
func (a *Agent) OpenSnapshot(ctx context.Context, id domain.SnapshotID, component domain.ComponentName) (SnapshotViewID, error) {
	s := a.snap
	if err := s.ready(); err != nil {
		return "", err
	}
	if s.cfg.Opener == nil {
		return "", fmt.Errorf("agent: no way to open dumps in this box: %w", domain.ErrNotReady)
	}
	dir, err := s.dir(id)
	if err != nil {
		return "", err
	}
	if err := pathElement("component", string(component)); err != nil {
		return "", err
	}
	core := filepath.Join(dir, string(component)+coreSuffix)
	binary := filepath.Join(dir, string(component)+binSuffix)
	for _, f := range []string{core, binary} {
		if _, err := os.Stat(f); errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("agent: snapshot %s has no dump of %s: %w", id, component, domain.ErrNotFound)
		}
	}
	v, err := s.cfg.Opener.OpenDump(ctx, core, binary)
	if err != nil {
		return "", err
	}
	return s.views.add(v), nil
}

// SnapshotGoroutines は SnapshotAPI を満たす。
func (a *Agent) SnapshotGoroutines(ctx context.Context, id SnapshotViewID) (gs []domain.Goroutine, err error) {
	err = a.snap.views.use(id, func(v port.SnapshotView) (err error) {
		gs, err = v.Goroutines(ctx)
		return err
	})
	return gs, err
}

// SnapshotStack は SnapshotAPI を満たす。
func (a *Agent) SnapshotStack(ctx context.Context, id SnapshotViewID, g domain.GoroutineID, depth int) (frames []domain.Frame, values []domain.FrameValues, err error) {
	err = a.snap.views.use(id, func(v port.SnapshotView) (err error) {
		frames, values, err = v.Stack(ctx, g, depth)
		return err
	})
	return frames, values, err
}

// SnapshotLoadValue は SnapshotAPI を満たす。
func (a *Agent) SnapshotLoadValue(ctx context.Context, id SnapshotViewID, ref domain.ValueRef) (value domain.Value, err error) {
	err = a.snap.views.use(id, func(v port.SnapshotView) (err error) {
		value, err = v.LoadValue(ctx, ref)
		return err
	})
	return value, err
}

// CloseSnapshot は SnapshotAPI を満たす。
func (a *Agent) CloseSnapshot(ctx context.Context, id SnapshotViewID) error {
	return a.snap.views.close(ctx, id)
}
