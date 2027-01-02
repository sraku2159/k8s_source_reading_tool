package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// このファイルは、初めて使うリポジトリで、起動に使うバージョンだけを先に取り込み、残りの履歴をあとからバックグラウンドで取り込む処理
// （docs/decisions/0042-first-start-download.md）。

// LaterHistory は、残りの履歴をあとから取り込むときに使う関数。
type LaterHistory struct {
	// Wait は、取り込みを始めてよくなるまで待つ。ctx が終わったら、そのエラーを返す。
	Wait func(ctx context.Context) error
	// Report は、リポジトリごとの取り込みの状態を受け取る。
	Report func(domain.HistoryDownload)
}

// WithLaterHistory は、リモートのリポジトリを初めて使うときに、Resolve が spec の参照先だけを取り込むようにする。残りの履歴は、
// h.Wait が戻ってからバックグラウンドで取り込む。この設定を付けた Fetcher は、使い終わったら Close で止める。同じ cacheDir に取り込む
// Fetcher は、1つだけにする。
func WithLaterHistory(h LaterHistory) Option {
	return func(f *Fetcher) {
		f.later = &laterHistory{LaterHistory: h, firstRetry: time.Minute, cleaned: map[string]bool{}, running: map[string]*download{}}
	}
}

// maxRetryDelay は、残りの履歴の取り込みに失敗したあと、もう一度始めるまでの時間の上限。失敗が続くたびに2倍にする。
const maxRetryDelay = 30 * time.Minute

// laterHistory は、クローンごとの、残りの履歴の取り込み。
type laterHistory struct {
	LaterHistory
	// firstRetry は、最初に失敗してから、もう一度始めるまでの時間。
	firstRetry time.Duration

	mu sync.Mutex
	// cleaned は、前のプロセスが残したファイルを消したクローン。
	cleaned map[string]bool
	running map[string]*download
	closed  bool
}

// download は、動いている取り込み1つ。done は、終わると閉じる。
type download struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// clean は、前のプロセスが途中で残したファイルを、クローン dir ごとに1回だけ消す。
func (l *laterHistory) clean(dir string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cleaned[dir] {
		return nil
	}
	if err := gitrepo.RemoveInterrupted(dir); err != nil {
		return err
	}
	l.cleaned[dir] = true
	return nil
}

// stop は、クローン dir の取り込みを止め、git が終わるまで待つ。
func (l *laterHistory) stop(dir string) {
	l.mu.Lock()
	d := l.running[dir]
	l.mu.Unlock()
	if d != nil {
		d.cancel()
		<-d.done
	}
}

// start は、クローン dir の残りの履歴の取り込みを始める。もう動いていれば何もしない。
func (l *laterHistory) start(location, dir string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.running[dir] != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &download{cancel: cancel, done: make(chan struct{})}
	l.running[dir] = d
	l.Report(domain.HistoryDownload{Location: gitrepo.MaskURLs(location), State: domain.HistoryWaiting})
	go func() {
		defer close(d.done)
		defer cancel()
		l.download(ctx, location, dir)
		l.Report(domain.HistoryDownload{Location: gitrepo.MaskURLs(location), State: domain.HistoryStopped})
		l.mu.Lock()
		delete(l.running, dir)
		l.mu.Unlock()
	}()
}

// download は、残りの履歴を取り込む。失敗したら、時間をおいて、成功するか ctx が終わるまで繰り返す。
func (l *laterHistory) download(ctx context.Context, location, dir string) {
	state := domain.HistoryDownload{Location: gitrepo.MaskURLs(location)}
	for delay := l.firstRetry; ; delay = min(2*delay, maxRetryDelay) {
		state.State, state.Output, state.Error = domain.HistoryWaiting, nil, ""
		l.Report(state)
		if l.Wait(ctx) != nil {
			return
		}
		state.State = domain.HistoryDownloading
		l.Report(state)
		err := gitrepo.FetchDepth(ctx, dir, location, gitrepo.AllHistory, func(o domain.CommandOutput) {
			if o.Phase != "" {
				state.Output = &o
				l.Report(state)
			}
		}, allRefs...)
		if err == nil || ctx.Err() != nil {
			return
		}
		state.State, state.Output, state.Error, state.RetryAt = domain.HistoryRetrying, nil, err.Error(), time.Now().Add(delay)
		l.Report(state)
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return
		}
	}
}

func (l *laterHistory) close() {
	l.mu.Lock()
	l.closed = true
	running := make([]*download, 0, len(l.running))
	for _, d := range l.running {
		d.cancel()
		running = append(running, d)
	}
	l.mu.Unlock()
	for _, d := range running {
		<-d.done
	}
}

// Close は、バックグラウンドの取り込みを止める。残りの履歴は、次に同じリポジトリを Resolve するか、ContinueHistory を呼ぶと、取り込み直す。
func (f *Fetcher) Close() error {
	if f.later != nil {
		f.later.close()
	}
	return nil
}

// ContinueHistory は、location のクローンに履歴がそろっていなければ、残りの履歴の取り込みをバックグラウンドで始める。プロセスを起動し直した
// あとに、途中だった取り込みをやり直すために使う。
func (f *Fetcher) ContinueHistory(location string) error {
	if err := gitrepo.CheckArg("location", location); err != nil {
		return err
	}
	dir := gitrepo.CachePath(f.cacheDir, location)
	defer f.lock(dir)()
	return f.continueHistory(location, dir)
}

func (f *Fetcher) continueHistory(location, dir string) error {
	if f.later == nil {
		return nil
	}
	shallow, err := gitrepo.Shallow(dir)
	if err != nil || !shallow {
		return err
	}
	if err := f.later.clean(dir); err != nil {
		return err
	}
	f.later.start(location, dir)
	return nil
}

// sync は、ref をコミットに解決できるように、location からクローン dir に取り込む。remote は、リモートのブランチとタグ（まだ聞いていなければ
// nil）。WithLaterHistory の設定があり、履歴がそろっていなければ、ref の指すものだけを取り込む。それ以外は、最新のブランチとタグをすべて
// 取り込む。
func (f *Fetcher) sync(ctx context.Context, location, dir string, spec domain.SourceSpec, remote map[string]string) error {
	if f.later == nil || filepath.IsAbs(location) { // このマシンのリポジトリは、すべて取り込んでも時間がかからない
		return f.syncClone(ctx, location, dir, spec.Ref)
	}
	// 同じクローンに2つの git fetch が取り込むと、片方が失敗する。残りの履歴は、Resolve が終わってから取り込み直す。
	f.later.stop(dir)
	if err := f.later.clean(dir); err != nil {
		return err
	}
	complete, err := hasAllHistory(ctx, dir)
	if err != nil {
		return err
	}
	if complete {
		return f.syncClone(ctx, location, dir, spec.Ref)
	}
	return f.fetchVersion(ctx, location, dir, spec, remote)
}

// hasAllHistory は、クローン dir に、取り込んだブランチとタグの履歴がそろっているかを返す。まだ何も取り込んでいなければ false。
func hasAllHistory(ctx context.Context, dir string) (bool, error) {
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		return false, nil
	}
	if shallow, err := gitrepo.Shallow(dir); err != nil || shallow {
		return false, err
	}
	refs, err := gitrepo.LocalRefs(ctx, dir)
	return len(refs) > 0, err
}

// fetchVersion は、spec.Ref の指すコミットだけを、履歴なしで取り込む。Ref がブランチ、タグ、省略していないハッシュのどれでもないか（v1.36.0~1 など）、
// リモートがこの取り込み方を断ったら、すべてのブランチとタグを取り込む。
func (f *Fetcher) fetchVersion(ctx context.Context, location, dir string, spec domain.SourceSpec, remote map[string]string) error {
	if err := prepareClone(ctx, dir); err != nil {
		return err
	}
	hash := gitrepo.IsCommitHash(spec.Ref)
	if remote == nil && !hash {
		var err error
		if remote, err = f.askRemote(ctx, location); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fetchError(location, fmt.Errorf("%w: %w", domain.ErrSourceUnreachable, err))
		}
	}
	var refspecs []string
	for _, name := range refNames(spec.Ref) {
		if remote[name] != "" {
			refspecs = append(refspecs, "+"+name+":"+name)
		}
	}
	switch {
	case len(refspecs) > 0:
	case hash:
		refspecs = []string{spec.Ref}
	case spec.Fixed():
		return fmt.Errorf("git source fetcher: %s has no tag %q: %w", gitrepo.MaskURLs(location), spec.Ref, domain.ErrNotFound)
	default:
		return f.syncClone(ctx, location, dir, spec.Ref)
	}
	f.running("fetch", "--depth=1", location, spec.Ref)
	err := gitrepo.FetchDepth(ctx, dir, location, 1, f.output, refspecs...)
	if err != nil && gitrepo.IsDepthRefused(err) {
		return f.syncClone(ctx, location, dir, spec.Ref)
	}
	return fetchError(location, err)
}

// fetchError は、location からの取り込みの失敗 err を、原因が分かれば domain のエラーで包む。文面では URL のユーザー情報をマスクする。
func fetchError(location string, err error) error {
	switch {
	case err == nil:
		return nil
	case gitrepo.IsMissingRepository(err):
		return fmt.Errorf("git source fetcher: repository %s does not exist: %w: %w", gitrepo.MaskURLs(location), domain.ErrNotFound, err)
	case gitrepo.IsGitError(err) && !errors.Is(err, domain.ErrSourceUnreachable):
		return fmt.Errorf("git source fetcher: fetch %s: %w: %w", gitrepo.MaskURLs(location), domain.ErrSourceUnreachable, err)
	default:
		return fmt.Errorf("git source fetcher: fetch %s: %w", gitrepo.MaskURLs(location), err)
	}
}
