// Package git は port.DocsSource を git の CLI（os/exec）で満たす実装。kubernetes/website のブランチごとに、
// 部分クローン（--filter=blob:none --depth 1）を作り、sparse-checkout で docs のページ（.md）と例のファイルだけを
// 取り出す（docs/decisions/0023-goal-driven-reading.md の「A. 公式ドキュメントの取り方」、#773）。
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

// sparsePatterns は、取り出すファイルの sparse-checkout の型（gitignore の書き方）。
var sparsePatterns = []string{"/" + domain.DocsPagesDir + "/**/*.md", "/" + domain.DocsExamplesDir + "/"}

// Source は port.DocsSource の git による実装。
type Source struct {
	location string
	dir      string
	// format は、いまの読み方を返す。
	format func() domain.DocsFormat

	mu sync.Mutex
	// docs は、このプロセスで取り出したバージョンの docs。バージョンごとに、プロセスが動いているあいだ1回だけ取り直す
	// （探すブランチが変わったら、もう1回取り直す）。
	docs map[domain.KubeVersion]taken
}

// taken は、branches の順に探して取り出した docs。
type taken struct {
	branches []string
	docs     domain.Docs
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
	branches := s.format().BranchesFor(version)
	if t, ok := s.docs[version]; ok && slices.Equal(t.branches, branches) {
		return t.docs, nil
	}
	var errs []error
	for _, branch := range branches {
		dir := filepath.Join(s.dir, branch)
		ok, err := s.prepare(ctx, dir, branch)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !ok {
			continue
		}
		d, err := read(ctx, dir)
		if err != nil {
			return domain.Docs{}, err
		}
		d.Version, d.Branch, d.RemoteURL = version, branch, gitrepo.WebURL(s.location)
		s.docs[version] = taken{branches: branches, docs: d}
		return d, nil
	}
	if len(errs) == 0 {
		return domain.Docs{}, fmt.Errorf("git docs source: none of the branches %q is in %s: %w",
			branches, gitrepo.MaskURLs(s.location), domain.ErrNotFound)
	}
	return domain.Docs{}, fmt.Errorf("git docs source: version %s: %w", version, errors.Join(errs...))
}

// prepare は、dir に branch の最新のファイルを取り出す。リモートに branch がなく、前に取ったクローンもなければ
// false を返す。
func (s *Source) prepare(ctx context.Context, dir, branch string) (bool, error) {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		// 取り直せなければ（ネットにつながらない、ブランチが消えた）、前に取ったものを使う。
		if _, err := git(ctx, dir, "fetch", "--quiet", "--depth=1", "--filter=blob:none", "origin",
			"+refs/heads/"+branch+":refs/remotes/origin/"+branch); err == nil {
			if _, err := git(ctx, dir, "checkout", "--quiet", "--force", "--detach", "refs/remotes/origin/"+branch); err != nil {
				return false, fmt.Errorf("git docs source: check out %s: %w", branch, err)
			}
		}
		return true, nil
	}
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
	if _, err := git(ctx, clone, append([]string{"sparse-checkout", "set", "--no-cone", "--"}, sparsePatterns...)...); err != nil {
		return false, fmt.Errorf("git docs source: sparse-checkout: %w", err)
	}
	if _, err := git(ctx, clone, "checkout", "--quiet", "--force", "--detach", "refs/remotes/origin/"+branch); err != nil {
		return false, fmt.Errorf("git docs source: check out %s: %w", branch, err)
	}
	if err := os.Rename(clone, dir); err != nil {
		return false, err
	}
	return true, nil
}

// isMissingBranch は、clone の失敗の原因が、リモートにブランチがないことかを返す。
func isMissingBranch(err error) bool {
	var ge *gitrepo.Error
	return errors.As(err, &ge) && strings.Contains(ge.Stderr, "not found in upstream")
}

// read は、dir の取り出したファイルと、HEAD のコミットを返す。シンボリックリンクとほかの種類のファイルは読まない。
func read(ctx context.Context, dir string) (domain.Docs, error) {
	commit, err := git(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return domain.Docs{}, fmt.Errorf("git docs source: %w", err)
	}
	pages, err := walk(dir, domain.DocsPagesDir, domain.IsDocsPagePath)
	if err != nil {
		return domain.Docs{}, err
	}
	examples, err := walk(dir, domain.DocsExamplesDir, domain.IsDocsExamplePath)
	if err != nil {
		return domain.Docs{}, err
	}
	return domain.Docs{Commit: strings.TrimSpace(string(commit)), Pages: pages, Examples: examples}, nil
}

// walk は、dir の下の sub のファイルのうち、keep を満たすものを、パスの文字列の順に返す。WalkDir はディレクトリごとに
// 名前の順にたどり、a-b.md を a/c.md のあとに返すので、並べ直す。
func walk(dir, sub string, keep func(string) bool) ([]domain.DocFile, error) {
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
	slices.SortFunc(out, func(a, b domain.DocFile) int { return strings.Compare(a.Path, b.Path) })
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
