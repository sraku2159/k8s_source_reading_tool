// Package git は port.SourceFetcher を git の CLI（os/exec）で満たす実装。Location ごとにクローンを
// CacheDir に持ち、参照先（ブランチ、タグ、コミット）をコミットに解決して、ファイルを取り出す。
// 手元の作業ツリー（SourceSpec.WorkingTree）は、HEAD と変更の有無を読むだけで、取り出さずにそのまま使う。
//
// 閲覧（port.SourceBrowser）は internal/adapter/sourcebrowser/git が別の型で満たす。取得と閲覧は契約の上で
// 状態を共有しないので分けてあり、同じクローンを読むのは実装の都合である（internal/adapter/internal/gitrepo）。
package git

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Fetcher は port.SourceFetcher の git による実装。
type Fetcher struct {
	cacheDir string
	output   func(domain.CommandOutput)
	mu       sync.Mutex
	locks    map[string]*sync.Mutex
	// later は、残りの履歴の取り込み。nil なら、いつもすべての履歴を取り込む。
	later *laterHistory
}

var _ port.SourceFetcher = (*Fetcher)(nil)

// Option は Fetcher の任意の設定。
type Option func(*Fetcher)

// WithOutput は、Resolve がリモートに問い合わせるときと取り込むときに、動かす git のコマンドとその出力を、1行ずつ output に渡す。
func WithOutput(output func(domain.CommandOutput)) Option {
	return func(f *Fetcher) { f.output = output }
}

// New は、クローンを cacheDir（絶対パス）の下に置く Fetcher を返す。
func New(cacheDir string, options ...Option) (*Fetcher, error) {
	if !filepath.IsAbs(cacheDir) {
		return nil, fmt.Errorf("git source fetcher: cache directory %q is not an absolute path: %w", cacheDir, domain.ErrInvalidPath)
	}
	f := &Fetcher{cacheDir: filepath.Clean(cacheDir), output: func(domain.CommandOutput) {}, locks: map[string]*sync.Mutex{}}
	for _, o := range options {
		o(f)
	}
	return f, nil
}

func (f *Fetcher) lock(path string) func() {
	f.mu.Lock()
	l, ok := f.locks[path]
	if !ok {
		l = &sync.Mutex{}
		f.locks[path] = l
	}
	f.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// Resolve は port.SourceFetcher を満たす。Ref の指すものがリモートと手元のクローンで違えば（upToDate）、Location から取り込んでから（sync）、
// Ref をコミットに解決する。ブランチ、タグ、コミットのハッシュのどれでも同じコミットに解決できる。
func (f *Fetcher) Resolve(ctx context.Context, spec domain.SourceSpec) (domain.ResolvedSource, error) {
	if err := gitrepo.CheckArg("location", spec.Location); err != nil {
		return domain.ResolvedSource{}, err
	}
	if spec.WorkingTree {
		return resolveWorkTree(ctx, spec)
	}
	if err := gitrepo.CheckArg("ref", spec.Ref); err != nil {
		return domain.ResolvedSource{}, err
	}
	location := spec.Location
	if abs, err := filepath.Abs(location); err == nil && isDir(abs) {
		location = abs
	}
	dir := gitrepo.CachePath(f.cacheDir, spec.Location)
	defer f.lock(dir)()
	current, refs := f.upToDate(ctx, spec, location, dir)
	var err error
	if !current {
		err = f.sync(ctx, location, dir, spec, refs)
	}
	// 取り込みに失敗しても、sync が止めた残りの履歴の取り込みは、やり直す。
	if err = errors.Join(err, f.continueHistory(location, dir)); err != nil {
		return domain.ResolvedSource{}, err
	}
	commit, err := revParse(ctx, dir, spec.Ref)
	if err != nil {
		return domain.ResolvedSource{}, err
	}
	remote := location
	if filepath.IsAbs(location) {
		out, _ := gitrepo.Git(ctx, location, "config", "--get", "remote.origin.url")
		remote = string(out)
	}
	return domain.ResolvedSource{Spec: spec, Commit: commit, RemoteURL: gitrepo.WebURL(remote)}, nil
}

// Local は、spec を、いまのクローンにあるものだけでコミットに解決する。Resolve と違い、リモートに問い合わせず、取り込みが
// 終わるのも待たないので、すぐに答える。クローンか参照先がなければ domain.ErrNotFound を返す。ブランチは、前に取り込んだときの
// コミットになる。作業ツリーの指定には domain.ErrInvalidArgument を返す。返す値の RemoteURL は空にする。
func (f *Fetcher) Local(ctx context.Context, spec domain.SourceSpec) (domain.ResolvedSource, error) {
	if spec.WorkingTree {
		return domain.ResolvedSource{}, fmt.Errorf("git source fetcher: a working tree has no clone: %w", domain.ErrInvalidArgument)
	}
	if err := errors.Join(gitrepo.CheckArg("location", spec.Location), gitrepo.CheckArg("ref", spec.Ref)); err != nil {
		return domain.ResolvedSource{}, err
	}
	dir := gitrepo.CachePath(f.cacheDir, spec.Location)
	if !isDir(dir) {
		return domain.ResolvedSource{}, fmt.Errorf("git source fetcher: %s has not been cloned yet: %w", gitrepo.MaskURLs(spec.Location), domain.ErrNotFound)
	}
	commit, err := revParse(ctx, dir, spec.Ref)
	if err != nil {
		return domain.ResolvedSource{}, err
	}
	return domain.ResolvedSource{Spec: spec, Commit: commit}, nil
}

// syncClone は、location の最新のブランチとタグを dir のクローンに取り込む。ref がコミットのハッシュで、
// ブランチやタグから届かないときは、そのコミットだけを取り込もうとする。クローンに履歴がそろっていなければ、そろえる。
func (f *Fetcher) syncClone(ctx context.Context, location, dir, ref string) error {
	if err := prepareClone(ctx, dir); err != nil {
		return err
	}
	shallow, err := gitrepo.Shallow(dir)
	if err != nil {
		return err
	}
	depth := 0
	if shallow {
		depth = gitrepo.AllHistory
	}
	f.running("fetch", location)
	if err := gitrepo.FetchDepth(ctx, dir, location, depth, f.output, allRefs...); err != nil {
		return fetchError(location, err)
	}
	if _, err := revParse(ctx, dir, ref); err != nil && gitrepo.IsCommitHash(ref) {
		// ブランチにもタグにも届かないコミット。取り込めなければ、あとの rev-parse が ErrNotFound を返す。
		f.running("fetch", location, ref)
		_ = gitrepo.Fetch(ctx, dir, location, f.output, ref)
	}
	return nil
}

// allRefs は、すべてのブランチとタグを、同じ名前で取り込む refspec。
var allRefs = []string{"+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*"}

// prepareClone は、dir に取り込み先のクローンがなければ作る。
func prepareClone(ctx context.Context, dir string) error {
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return err
		}
		if err := gitrepo.InitBare(ctx, dir); err != nil {
			return err
		}
	}
	return writeAttributes(dir)
}

// running は、これから動かす git のコマンドを、オプションを省いて f.output に渡す。
func (f *Fetcher) running(args ...string) {
	f.output(domain.CommandOutput{Text: gitrepo.MaskURLs("git " + strings.Join(args, " "))})
}

func revParse(ctx context.Context, dir, ref string) (string, error) {
	out, err := gitrepo.Git(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		if gitrepo.IsGitError(err) {
			return "", fmt.Errorf("git source fetcher: ref %q: %w", ref, domain.ErrNotFound)
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func resolveWorkTree(ctx context.Context, spec domain.SourceSpec) (domain.ResolvedSource, error) {
	notFound := func(why string) error {
		return fmt.Errorf("git source fetcher: %q is not a working tree (%s): %w", gitrepo.MaskURLs(spec.Location), why, domain.ErrNotFound)
	}
	abs, err := filepath.Abs(spec.Location)
	if err != nil || !isDir(abs) {
		return domain.ResolvedSource{}, notFound("not a directory")
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return domain.ResolvedSource{}, notFound(err.Error())
	}
	top, err := gitrepo.Git(ctx, abs, "rev-parse", "--show-toplevel")
	if err != nil {
		if gitrepo.IsGitError(err) {
			return domain.ResolvedSource{}, notFound("not in a git repository")
		}
		return domain.ResolvedSource{}, err
	}
	if t, err := filepath.EvalSymlinks(strings.TrimSpace(string(top))); err != nil || t != abs {
		return domain.ResolvedSource{}, notFound("not the top of a working tree")
	}
	head, err := gitrepo.Git(ctx, abs, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		if gitrepo.IsGitError(err) {
			return domain.ResolvedSource{}, notFound("no commit")
		}
		return domain.ResolvedSource{}, err
	}
	status, err := gitrepo.Git(ctx, abs, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return domain.ResolvedSource{}, err
	}
	remote, _ := gitrepo.Git(ctx, abs, "config", "--get", "remote.origin.url")
	return domain.ResolvedSource{
		Spec:      spec,
		Commit:    strings.TrimSpace(string(head)),
		RemoteURL: gitrepo.WebURL(string(remote)),
		WorkTree:  abs,
		Dirty:     strings.TrimSpace(string(status)) != "",
	}, nil
}

// writeAttributes は、git archive が .gitattributes の export-ignore と export-subst を解釈しないよう、
// クローンの info/attributes（.gitattributes より優先する）に書く。取り出すファイルを、閲覧が返すコミットの
// 中身（cat-file blob）と同じにするため。
func writeAttributes(dir string) error {
	if err := os.MkdirAll(filepath.Join(dir, "info"), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "info", "attributes"), []byte("* -export-ignore -export-subst\n"), 0o644)
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// Fetch は port.SourceFetcher を満たす。git archive の出力を destination に展開する。同じコミットを取り出した
// ディレクトリなら、追跡しているファイルを上書きして戻す。追跡していないファイルには触らない。
func (f *Fetcher) Fetch(ctx context.Context, src domain.ResolvedSource, destination string) error {
	if src.WorkTree != "" {
		return fmt.Errorf("git source fetcher: %q is a working tree and is used as it is: %w", src.WorkTree, domain.ErrInvalidArgument)
	}
	if !gitrepo.IsCommitHash(src.Commit) {
		return fmt.Errorf("git source fetcher: %q is not a full commit hash: %w", src.Commit, domain.ErrInvalidArgument)
	}
	if !filepath.IsAbs(destination) {
		return fmt.Errorf("git source fetcher: destination %q is not an absolute path: %w", destination, domain.ErrInvalidPath)
	}
	dir := gitrepo.CachePath(f.cacheDir, src.Spec.Location)
	defer f.lock(dir)()
	if _, err := gitrepo.Git(ctx, dir, "cat-file", "-e", src.Commit+"^{commit}"); err != nil {
		if gitrepo.IsGitError(err) {
			return fmt.Errorf("git source fetcher: commit %s is not in the clone (Resolve first): %w", src.Commit, domain.ErrNotFound)
		}
		return err
	}
	if err := os.MkdirAll(destination, 0o755); err != nil {
		return err
	}
	if err := writeAttributes(dir); err != nil {
		return err
	}
	cmd := gitrepo.Command(ctx, dir, "archive", "--format=tar", src.Commit)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	extractErr := extract(tar.NewReader(stdout), destination)
	_, _ = io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("git source fetcher: git archive: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return extractErr
}

// extract は tar を root の下に展開する。root の外を指すパスと、シンボリックリンクを通るパスは拒否する。
func extract(tr *tar.Reader, root string) error {
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		rel, err := domain.CleanRepoPath(strings.TrimSuffix(h.Name, "/"))
		if err != nil {
			return err
		}
		target := filepath.Join(root, filepath.FromSlash(rel))
		if err := checkParents(root, target); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(target, 0o755)
		case tar.TypeReg:
			err = writeFile(target, tr, fs.FileMode(h.Mode)&0o755|0o644)
		case tar.TypeSymlink:
			err = writeSymlink(target, h.Linkname)
		default:
			err = fmt.Errorf("git source fetcher: unsupported entry %q (type %c)", h.Name, h.Typeflag)
		}
		if err != nil {
			return err
		}
	}
}

// checkParents は、target の root からの途中のディレクトリにシンボリックリンクがないことを確かめる
// （リンク経由で root の外に書かない）。
func checkParents(root, target string) error {
	rel, err := filepath.Rel(root, filepath.Dir(target))
	if err != nil {
		return err
	}
	cur := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "." || part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("git source fetcher: %q goes through a symbolic link: %w", target, domain.ErrInvalidPath)
		}
	}
	return nil
}

func writeFile(target string, r io.Reader, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	// 前のものがシンボリックリンクや読み取り専用でも置き換えられるよう、消してから作る。
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, r); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func writeSymlink(target, linkname string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	return os.Symlink(linkname, target)
}
