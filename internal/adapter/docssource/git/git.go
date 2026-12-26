// Package git は port.DocsSource を git の CLI（os/exec）で満たす実装。kubernetes/website のブランチごとに、
// 部分クローン（--filter=blob:none --depth 1）を作り、sparse-checkout で docs のページ（.md）と、ページの中に入れる
// ファイルだけを取り出す（docs/decisions/0023-goal-driven-reading.md の「A. 公式ドキュメントの取り方」、#773）。
// release-1.36 で、取り出すファイルは約 20MB、クローンの .git は約 17MB になる。
package git

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// DefaultLocation は、公式ドキュメントのリポジトリ。
const DefaultLocation = "https://github.com/kubernetes/website"

// sparsePatterns は、取り出すファイルの sparse-checkout の型（gitignore の書き方）。どの置き場所を使うかは取り出したあとに
// 決まるので、layouts のすべての置き場所を並べる。ブランチにないディレクトリの型は、何も取り出さない。
func sparsePatterns(layouts []domain.DocsLayout) []string {
	var out []string
	for _, l := range layouts {
		out = append(out, "/"+l.PagesDir+"/**/*.md")
		switch {
		case l.ExamplesDir == "":
		case len(l.ExampleFiles) == 0:
			out = append(out, "/"+l.ExamplesDir+"/")
		default:
			for _, name := range l.ExampleFiles {
				out = append(out, "/"+l.ExamplesDir+"/**/"+name)
			}
		}
		if l.IncludesDir != "" {
			out = append(out, "/"+l.IncludesDir+"/**/*.md")
		}
		if l.GlossaryDir != "" {
			out = append(out, "/"+l.GlossaryDir+"/")
		}
		for _, name := range l.ExcludedDirs {
			out = append(out, "!/"+l.PagesDir+"/**/"+name+"/**")
		}
	}
	return out
}

// Source は port.DocsSource の git による実装。
type Source struct {
	location string
	dir      string
	// format は、いまの読み方を返す。
	format func() domain.DocsFormat

	mu sync.Mutex
	// docs は、このプロセスで取り出したバージョンの docs。バージョンごとに、プロセスが動いているあいだ1回だけ取り直す
	// （読み方が変わったら、もう1回取り直す）。
	docs map[domain.KubeVersion]taken
}

// taken は、format で取り出した docs。
type taken struct {
	format domain.DocsFormat
	docs   domain.Docs
}

var _ port.DocsSource = (*Source)(nil)

// New は、location のリポジトリのクローンを cacheDir（絶対パス）の下に置き、format のブランチの順に docs を探す Source を返す。
// format は docs を探すたびに呼ぶので、読み方が変わったら、次から新しいブランチを探す。
func New(cacheDir, location string, format func() domain.DocsFormat) (*Source, error) {
	if !filepath.IsAbs(cacheDir) {
		return nil, fmt.Errorf("git docs source: cache directory %q is not an absolute path: %w", cacheDir, domain.ErrInvalidPath)
	}
	if err := gitrepo.CheckArg("location", location); err != nil {
		return nil, fmt.Errorf("git docs source: %w", err)
	}
	if format == nil {
		return nil, fmt.Errorf("git docs source: no docs format: %w", domain.ErrInvalidArgument)
	}
	if err := format().Validate(); err != nil {
		return nil, fmt.Errorf("git docs source: %w", err)
	}
	sum := sha256.Sum256([]byte(location))
	return &Source{
		location: location,
		format:   format,
		dir:      filepath.Join(filepath.Clean(cacheDir), "docs", hex.EncodeToString(sum[:8])),
		docs:     map[domain.KubeVersion]taken{},
	}, nil
}

// Docs は port.DocsSource を満たす。domain.DocsFormat の BranchesFor の順にブランチを探す。前に取ったブランチのクローンが
// あれば取り直しを試み、取り直せなくてもそのクローンを使う。クローンがなく、ブランチがリモートにないときは次の
// ブランチに移る。
func (s *Source) Docs(ctx context.Context, version domain.KubeVersion) (domain.Docs, error) {
	if version.Major == 0 {
		return domain.Docs{}, fmt.Errorf("git docs source: version %s: %w", version, domain.ErrInvalidArgument)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	format := s.format()
	branches := format.BranchesFor(version)
	if t, ok := s.docs[version]; ok && t.format.Equal(format) {
		return t.docs, nil
	}
	var errs []error
	for _, branch := range branches {
		dir := filepath.Join(s.dir, branch)
		patterns := sparsePatterns(format.Layouts)
		ok, stale, err := s.prepare(ctx, dir, branch, patterns)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !ok {
			continue
		}
		d, err := read(ctx, dir, format)
		if err != nil {
			// 前に取ったものにページがないのは、取り直せていないことが原因かもしれないので、そのエラーも一緒に返す。
			return domain.Docs{}, errors.Join(err, stale)
		}
		d.Version, d.Branch, d.RemoteURL = version, branch, gitrepo.WebURL(s.location)
		if stale == nil || hasSparse(ctx, dir, patterns) {
			s.docs[version] = taken{format: format, docs: d}
		}
		return d, nil
	}
	if len(errs) == 0 {
		return domain.Docs{}, fmt.Errorf("git docs source: none of the branches %q is in %s: %w",
			branches, gitrepo.MaskURLs(s.location), domain.ErrNotFound)
	}
	return domain.Docs{}, fmt.Errorf("git docs source: version %s: %w", version, errors.Join(errs...))
}

// prepare は、dir に branch の最新のファイルのうち、patterns に合うものを取り出す。リモートに branch がなく、前に取ったクローンも
// なければ、ok に false を返す。前に取ったクローンを取り直せなかったときは、そのエラーを stale に返す（クローンはそのまま使える）。
func (s *Source) prepare(ctx context.Context, dir, branch string, patterns []string) (ok bool, stale, err error) {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		// 取り直せなければ（ネットにつながらない、ブランチが消えた）、前に取ったものを使う。
		if _, err := git(ctx, dir, "fetch", "--quiet", "--depth=1", "--filter=blob:none", "origin",
			"+refs/heads/"+branch+":refs/remotes/origin/"+branch); err != nil {
			return true, fmt.Errorf("git docs source: fetch %s: %w", branch, err), nil
		}
		// 前に取ったときと読み方が違えば、取り出すファイルも違う。
		if err := setSparse(ctx, dir, patterns); err != nil {
			return false, nil, err
		}
		if _, err := git(ctx, dir, "checkout", "--quiet", "--force", "--detach", "refs/remotes/origin/"+branch); err != nil {
			return false, nil, fmt.Errorf("git docs source: check out %s: %w", branch, err)
		}
		return true, nil, nil
	}
	ok, err = s.clone(ctx, dir, branch, patterns)
	return ok, nil, err
}

// clone は、branch を取ってきて、patterns に合うファイルを dir に取り出す。リモートに branch がなければ false を返す。
func (s *Source) clone(ctx context.Context, dir, branch string, patterns []string) (bool, error) {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return false, err
	}
	// 途中で失敗したクローンを残さないよう、別の名前に作ってから移す。
	tmp, err := os.MkdirTemp(s.dir, "."+branch+".tmp-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(tmp)
	clone := filepath.Join(tmp, "repo")
	// location は「--」のあとに置き、オプションとして解釈されないようにする。
	if _, err := git(ctx, tmp, "clone", "--quiet", "--filter=blob:none", "--no-checkout", "--depth=1", "--single-branch",
		"--branch", branch, "--", s.location, clone); err != nil {
		if isMissingBranch(err) {
			return false, nil
		}
		return false, fmt.Errorf("git docs source: clone %s of %s: %w", branch, gitrepo.MaskURLs(s.location), err)
	}
	if err := setSparse(ctx, clone, patterns); err != nil {
		return false, err
	}
	if _, err := git(ctx, clone, "checkout", "--quiet", "--force", "--detach", "refs/remotes/origin/"+branch); err != nil {
		return false, fmt.Errorf("git docs source: check out %s: %w", branch, err)
	}
	if err := os.Rename(clone, dir); err != nil {
		return false, err
	}
	return true, nil
}

// setSparse は、dir のクローンで取り出すファイルを patterns に合うものにする。
func setSparse(ctx context.Context, dir string, patterns []string) error {
	if _, err := git(ctx, dir, append([]string{"sparse-checkout", "set", "--no-cone", "--"}, patterns...)...); err != nil {
		return fmt.Errorf("git docs source: sparse-checkout: %w", err)
	}
	return nil
}

// hasSparse は、dir のクローンで取り出したファイルが、patterns に合うものかを返す。
func hasSparse(ctx context.Context, dir string, patterns []string) bool {
	b, err := git(ctx, dir, "sparse-checkout", "list")
	return err == nil && slices.Equal(strings.Split(strings.TrimSpace(string(b)), "\n"), patterns)
}

// isMissingBranch は、clone の失敗の原因が、リモートにブランチがないことかを返す。
func isMissingBranch(err error) bool {
	var ge *gitrepo.Error
	return errors.As(err, &ge) && strings.Contains(ge.Stderr, "not found in upstream")
}

// read は、dir の取り出したファイルと、HEAD のコミットを返す。シンボリックリンクとほかの種類のファイルは読まない。ページの
// 置き場所は、format の Layouts の順に見て、ページがあった最初のものにする。どこにもなければエラーを返す。
func read(ctx context.Context, dir string, format domain.DocsFormat) (domain.Docs, error) {
	commit, err := git(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return domain.Docs{}, fmt.Errorf("git docs source: %w", err)
	}
	var tried []string
	for _, l := range format.Layouts {
		pages, err := walk(dir, l.PagesDir, l.IsPage)
		if err != nil {
			return domain.Docs{}, err
		}
		if len(pages) == 0 {
			tried = append(tried, l.PagesDir)
			continue
		}
		examples, err := walk(dir, l.ExamplesDir, l.IsExample)
		if err != nil {
			return domain.Docs{}, err
		}
		includes, err := walk(dir, l.IncludesDir, l.IsPartial)
		if err != nil {
			return domain.Docs{}, err
		}
		glossary, err := walk(dir, l.GlossaryDir, l.IsPartial)
		if err != nil {
			return domain.Docs{}, err
		}
		partials := append(includes, glossary...)
		slices.SortFunc(partials, byPath)
		return domain.Docs{Commit: strings.TrimSpace(string(commit)), Pages: pages, Examples: examples, Partials: partials}, nil
	}
	return domain.Docs{}, fmt.Errorf("git docs source: no page (.md) under %q", tried)
}

func byPath(a, b domain.DocFile) int { return strings.Compare(a.Path, b.Path) }

// walk は、dir の下の sub のファイルのうち、keep を満たすものを、パスの文字列の順に返す。WalkDir はディレクトリごとに
// 名前の順にたどり、a-b.md を a/c.md のあとに返すので、並べ直す。sub が空なら何も返さない。
func walk(dir, sub string, keep func(string) bool) ([]domain.DocFile, error) {
	if sub == "" {
		return nil, nil
	}
	var out []domain.DocFile
	err := filepath.WalkDir(filepath.Join(dir, filepath.FromSlash(sub)), func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !e.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !keep(rel) {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out = append(out, domain.DocFile{Path: rel, Content: b})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("git docs source: read %s: %w", sub, err)
	}
	slices.SortFunc(out, byPath)
	return out, nil
}

// git は、dir で git を実行する。git の全体設定（global と system）は外す（執筆者の設定で取り出す中身が変わらない
// よう）。gitrepo.Command の対話の入力とプロトコルの制限はそのまま使う。
func git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := gitrepo.Command(ctx, dir, args...)
	cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &gitrepo.Error{Args: args, Err: err, Stderr: strings.TrimSpace(stderr.String())}
	}
	return stdout.Bytes(), nil
}
