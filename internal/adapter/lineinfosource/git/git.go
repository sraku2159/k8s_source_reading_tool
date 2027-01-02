// Package git は port.LineInfoSource の実装。手元のクローンの git の履歴から、ソースコードの1行を変更した PR を
// さかのぼって（新しいものから）返す。
//
//   - 行の履歴は `git log --first-parent -L<行>,<行>:<パス> <コミット>` で取る。--first-parent では、PR を入れた
//     マージコミットを、最初の親との差分で1つの変更として見るので、出てくるコミットがそのまま PR の単位になる。
//     行番号は git が各コミットでの位置に追い直すので、行が上下に動いてもさかのぼれる
//     （https://git-scm.com/docs/git-log#Documentation/git-log.txt--Lltstartgtltendgtltfilegt）。
//   - PR の番号はコミットのメッセージから取る。Kubernetes は PR をマージコミット（題名が
//     `Merge pull request #<番号> from <ブランチ>`、本文の最初の行が PR の題名）で入れる。squash で入れる
//     リポジトリの `<題名> (#<番号>)` の形も読む。どちらでもないコミット（PR を通らない変更）は飛ばす。
//   - PR の本文は git にないので、KEP は Config.Details（GitHub の実装）があるときだけ添える。
//
// 読むクローンは、作業ツリーならその作業ツリー、それ以外は取得の実装（sourcefetcher/git）が CacheDir に作った
// クローンで、これは実装の都合で同じ場所を読むだけである（internal/adapter/internal/gitrepo）。
package git

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "git"

const (
	// maxCommits は、1つの行について読む履歴のコミットの数の上限。Kubernetes のよく変わる行でも数十件に収まる。
	maxCommits = 100
	// MaxPullRequests は、1つの行について返す PR の数の上限（新しいものから）。Details に渡す数もこれを超えない。
	MaxPullRequests = 30
)

// Details は、PR の番号から PR の題名、URL、マージした日時、KEP を引く。GitHub の実装（lineinfosource/github の
// Source.PullRequests）が満たす。返す表に番号がない PR は、git から読んだ情報のまま返す。
type Details interface {
	PullRequests(ctx context.Context, remoteURL string, numbers []int) (map[int]domain.PullRequest, error)
}

// Config は Source の設定。
type Config struct {
	// CacheDir は、取得の実装（sourcefetcher/git）がクローンを置くディレクトリ（絶対パス）。
	CacheDir string
	// Details は、PR の本文から KEP を引く取得元を返す。トークンは動いているあいだに変わるので、行を調べるたびに呼ぶ。Details が
	// nil か、nil を返せば、KEP を添えず、LineInfo.KEPsSkipped で知らせる。
	Details func() (Details, error)
}

// Source は port.LineInfoSource を手元の git の履歴で満たす。
type Source struct {
	cacheDir string
	details  func() (Details, error)
}

var _ port.LineInfoSource = (*Source)(nil)

// New は Source を作る。
func New(cfg Config) (*Source, error) {
	if !filepath.IsAbs(cfg.CacheDir) {
		return nil, fmt.Errorf("git line info source: cache directory %q is not an absolute path: %w", cfg.CacheDir, domain.ErrInvalidPath)
	}
	details := cfg.Details
	if details == nil {
		details = func() (Details, error) { return nil, nil }
	}
	return &Source{cacheDir: filepath.Clean(cfg.CacheDir), details: details}, nil
}

// ForLine は port.LineInfoSource を満たす。src.RemoteURL は GitHub のリポジトリ（PR の URL を作るのに使う）、
// src.Commit は完全なハッシュであること。line は 1 から数える。PR は新しいものから並ぶ。
func (s *Source) ForLine(ctx context.Context, src domain.ResolvedSource, path string, line int) (domain.LineInfo, error) {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return domain.LineInfo{}, err
	}
	if line < 1 {
		return domain.LineInfo{}, fmt.Errorf("%w: line %d", domain.ErrInvalidArgument, line)
	}
	if !gitrepo.IsCommitHash(src.Commit) {
		return domain.LineInfo{}, fmt.Errorf("git line info source: %q is not a full commit hash: %w", src.Commit, domain.ErrInvalidArgument)
	}
	web := gitrepo.WebURL(src.RemoteURL)
	if !strings.HasPrefix(web, "https://github.com/") {
		// PR の番号は GitHub のもので、URL も GitHub の形でしか作れない。
		return domain.LineInfo{}, fmt.Errorf("git line info source: %q is not a GitHub repository: %w", gitrepo.MaskURLs(src.RemoteURL), domain.ErrInvalidArgument)
	}

	prs, err := s.history(ctx, gitrepo.RepoDir(s.cacheDir, src), src.Commit, p, line, web)
	if err != nil {
		return domain.LineInfo{}, err
	}
	details, err := s.details()
	if err != nil {
		return domain.LineInfo{}, fmt.Errorf("git line info source: pull request details: %w", err)
	}
	if details != nil && len(prs) > 0 {
		numbers := make([]int, len(prs))
		for i, pr := range prs {
			numbers[i] = pr.Number
		}
		got, err := details.PullRequests(ctx, web, numbers)
		if err != nil {
			return domain.LineInfo{}, fmt.Errorf("git line info source: pull request details: %w", err)
		}
		for i, pr := range prs {
			d, ok := got[pr.Number]
			if !ok {
				continue
			}
			if d.Title != "" {
				prs[i].Title = d.Title
			}
			if strings.HasPrefix(d.URL, "https://") {
				prs[i].URL = d.URL
			}
			if !d.MergedAt.IsZero() {
				prs[i].MergedAt = d.MergedAt
			}
			prs[i].KEPs = d.KEPs
		}
	}
	return domain.LineInfo{PullRequests: prs, KEPsSkipped: details == nil && len(prs) > 0}, nil
}

// record と field は、git log の出力の区切り。コミットのメッセージには現れない制御文字を使う。引数に NUL は
// 渡せないので、--format には git の書き方（%x1e、%x00）で渡す。
const (
	record = "\x1e"
	field  = "\x00"

	logFormat = "%x1e%H%x00%ct%x00%B"
)

// history は、dir のクローンで、commit の path の line 行を変更した PR を新しいものから返す。
func (s *Source) history(ctx context.Context, dir, commit, path string, line int, web string) ([]domain.PullRequest, error) {
	// -L の引数は「<行>,<行>:<パス>」で、パスはオプションにならない。コミットは完全なハッシュに確かめてある。
	out, err := gitrepo.Git(ctx, dir, "log", "--first-parent", "--no-color", "--no-patch",
		"--max-count="+strconv.Itoa(maxCommits), "--format="+logFormat,
		"-L"+strconv.Itoa(line)+","+strconv.Itoa(line)+":"+path, commit)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		if gitrepo.IsGitError(err) {
			// ファイルがない、行がファイルの末尾より後にある、コミットがクローンにない、のどれか。
			return nil, fmt.Errorf("git line info source: history of %s:%d at %s: %w: %w", path, line, commit, domain.ErrNotFound, err)
		}
		return nil, err
	}
	var prs []domain.PullRequest
	seen := map[int]bool{}
	for _, rec := range strings.Split(string(out), record) {
		f := strings.SplitN(rec, field, 3)
		if len(f) != 3 {
			continue
		}
		sec, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("git line info source: commit time %q of %s: %w", f[1], f[0], err)
		}
		n, title, ok := ParseMessage(f[2])
		if !ok || seen[n] {
			continue
		}
		seen[n] = true
		prs = append(prs, domain.PullRequest{
			Number:   n,
			Title:    title,
			URL:      fmt.Sprintf("%s/pull/%d", web, n),
			MergedAt: time.Unix(sec, 0).UTC(),
		})
		if len(prs) == MaxPullRequests {
			break
		}
	}
	return prs, nil
}

var (
	// mergeSubject は GitHub のマージコミットの題名（https://github.com/kubernetes/kubernetes/commits/master の
	// 「Merge pull request #<番号> from <ブランチ>」）。
	mergeSubject = regexp.MustCompile(`^Merge pull request #([1-9][0-9]{0,8}) from \S+$`)
	// squashSubject は squash で入れたコミットの題名（「<題名> (#<番号>)」）。
	squashSubject = regexp.MustCompile(`^(.+) \(#([1-9][0-9]{0,8})\)$`)
)

// ParseMessage は、コミットのメッセージから PR の番号と題名を読む。PR のコミットでなければ ok は false。
func ParseMessage(message string) (number int, title string, ok bool) {
	lines := strings.Split(strings.TrimSpace(message), "\n")
	subject := strings.TrimSpace(lines[0])
	if m := mergeSubject.FindStringSubmatch(subject); m != nil {
		n, _ := strconv.Atoi(m[1])
		// マージコミットの本文の最初の行が PR の題名。
		for _, l := range lines[1:] {
			if l = strings.TrimSpace(l); l != "" {
				return n, l, true
			}
		}
		return n, "", true
	}
	if m := squashSubject.FindStringSubmatch(subject); m != nil {
		n, _ := strconv.Atoi(m[2])
		return n, strings.TrimSpace(m[1]), true
	}
	return 0, "", false
}
