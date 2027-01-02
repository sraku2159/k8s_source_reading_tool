// Package git は port.SourceBrowser を git の CLI（os/exec）で満たす実装。解決した参照先のコミットの
// ファイルの中身と、行の変更の履歴（git log -L）を読む。
//
// 取得（port.SourceFetcher）は internal/adapter/sourcefetcher/git が別の型で満たす。この型は取得の結果
// （domain.ResolvedSource）を引数で受け取るだけで、取得の型とは状態を共有しない。読むクローンは、作業ツリーなら
// その作業ツリー、それ以外は取得の実装が CacheDir に作ったクローンで、これは実装の都合で同じ場所を読むだけである
// （internal/adapter/internal/gitrepo）。
package git

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Browser は port.SourceBrowser の git による実装。
type Browser struct {
	cacheDir string
}

var _ port.SourceBrowser = Browser{}

// New は、取得の実装（sourcefetcher/git）の cacheDir（絶対パス）にあるクローンを読む Browser を返す。
func New(cacheDir string) (Browser, error) {
	if !filepath.IsAbs(cacheDir) {
		return Browser{}, fmt.Errorf("git source browser: cache directory %q is not an absolute path: %w", cacheDir, domain.ErrInvalidPath)
	}
	return Browser{cacheDir: filepath.Clean(cacheDir)}, nil
}

func (b Browser) check(src domain.ResolvedSource) error {
	if !gitrepo.IsCommitHash(src.Commit) {
		return fmt.Errorf("git source browser: %q is not a full commit hash: %w", src.Commit, domain.ErrInvalidArgument)
	}
	return nil
}

// ReadFile は port.SourceBrowser を満たす。作業ツリーの参照先も、書き換え中の中身ではなく Commit の中身を返す。
func (b Browser) ReadFile(ctx context.Context, src domain.ResolvedSource, path string) ([]byte, error) {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return nil, err
	}
	if err := b.check(src); err != nil {
		return nil, err
	}
	out, err := gitrepo.Git(ctx, gitrepo.RepoDir(b.cacheDir, src), "cat-file", "blob", src.Commit+":"+p)
	if err != nil {
		if gitrepo.IsGitError(err) {
			return nil, fmt.Errorf("git source browser: file %q at %s: %w", p, src.Commit, domain.ErrNotFound)
		}
		return nil, err
	}
	return out, nil
}

// ListDir は port.SourceBrowser を満たす。git ls-tree で Commit のディレクトリの中身を読む。作業ツリーの参照先も、
// 書き換え中の中身ではなく Commit の中身を返す。シンボリックリンクはファイルとして返し、サブモジュールは含めない。
func (b Browser) ListDir(ctx context.Context, src domain.ResolvedSource, dir string) ([]domain.DirEntry, error) {
	d, err := domain.CleanRepoDir(dir)
	if err != nil {
		return nil, err
	}
	if err := b.check(src); err != nil {
		return nil, err
	}
	repo, object := gitrepo.RepoDir(b.cacheDir, src), src.Commit+":"+d
	notFound := fmt.Errorf("git source browser: directory %q at %s: %w", d, src.Commit, domain.ErrNotFound)
	// ls-tree はファイルを指す名前を断るが、サブモジュール（コミットを指す名前）はそのコミットの中身を出してしまうので、
	// 先に種類を確かめる。
	kind, err := gitrepo.Git(ctx, repo, "cat-file", "-t", object)
	if err != nil {
		if gitrepo.IsGitError(err) {
			return nil, notFound
		}
		return nil, err
	}
	if strings.TrimSpace(string(kind)) != "tree" {
		return nil, notFound
	}
	out, err := gitrepo.Git(ctx, repo, "ls-tree", "-z", object)
	if err != nil {
		return nil, err
	}
	return parseTree(out)
}

// parseTree は git ls-tree -z の出力（<mode> SP <type> SP <object> TAB <name> NUL の並び）を、名前の順の項目にする。
// git ls-tree は名前の順に出すが、ここでも並べ直して順序を保証する。
func parseTree(out []byte) ([]domain.DirEntry, error) {
	entries := []domain.DirEntry{}
	for _, rec := range strings.Split(string(out), "\x00") {
		if rec == "" {
			continue
		}
		meta, name, ok := strings.Cut(rec, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 || name == "" {
			return nil, fmt.Errorf("git source browser: unexpected ls-tree record %q", rec)
		}
		switch fields[1] {
		case "tree":
			entries = append(entries, domain.DirEntry{Name: name, Dir: true})
		case "blob":
			entries = append(entries, domain.DirEntry{Name: name})
		}
	}
	slices.SortFunc(entries, func(a, b domain.DirEntry) int { return strings.Compare(a.Name, b.Name) })
	return entries, nil
}

// Permalink は port.SourceBrowser を満たす。GitHub 形式（<リポジトリの URL>/blob/<コミット>/<パス>#L<行>）の URL を返す。
func (b Browser) Permalink(src domain.ResolvedSource, path string, line int) (string, error) {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return "", err
	}
	if err := b.check(src); err != nil {
		return "", err
	}
	if line < 1 {
		return "", fmt.Errorf("git source browser: line %d: %w", line, domain.ErrInvalidArgument)
	}
	if !strings.HasPrefix(src.RemoteURL, "https://") {
		return "", fmt.Errorf("git source browser: %q has no https remote URL for a permalink: %w", src.Spec.Location, domain.ErrNotFound)
	}
	segments := strings.Split(p, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return fmt.Sprintf("%s/blob/%s/%s#L%d", strings.TrimSuffix(src.RemoteURL, "/"), src.Commit, strings.Join(segments, "/"), line), nil
}

// LineHistory は port.SourceBrowser を満たす。git log -L で、その行を変更したコミットを新しいものから返す。
func (b Browser) LineHistory(ctx context.Context, src domain.ResolvedSource, path string, line int) ([]domain.Commit, error) {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return nil, err
	}
	if err := b.check(src); err != nil {
		return nil, err
	}
	if line < 1 {
		return nil, fmt.Errorf("git source browser: line %d: %w", line, domain.ErrInvalidArgument)
	}
	dir := gitrepo.RepoDir(b.cacheDir, src)
	if missing, err := gitrepo.HistoryMissing(dir, src.Commit); err != nil {
		return nil, err
	} else if missing {
		return nil, fmt.Errorf("git source browser: history of %s: %w", src.Commit, domain.ErrHistoryIncomplete)
	}
	// -L の引数は「<行>,<行>:<パス>」で、パスはオプションにならない。コミットは完全なハッシュに確かめてある。
	out, err := gitrepo.Git(ctx, dir, "log", "--no-color", "--no-patch",
		"--format=%H%x00%an%x00%ct%x00%s", "-L"+strconv.Itoa(line)+","+strconv.Itoa(line)+":"+p, src.Commit)
	if err != nil {
		if gitrepo.IsGitError(err) {
			return nil, fmt.Errorf("git source browser: history of %s:%d at %s: %w", p, line, src.Commit, domain.ErrNotFound)
		}
		return nil, err
	}
	var commits []domain.Commit
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.SplitN(l, "\x00", 4)
		if len(f) != 4 {
			continue
		}
		sec, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("git source browser: commit time %q: %w", f[2], err)
		}
		commits = append(commits, domain.Commit{Hash: f[0], Author: f[1], Time: time.Unix(sec, 0).UTC(), Subject: f[3]})
	}
	return commits, nil
}
