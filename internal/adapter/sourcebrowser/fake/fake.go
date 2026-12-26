// Package fake は port.SourceBrowser のフェイク実装。フェイクの SourceFetcher（internal/adapter/sourcefetcher/fake）が
// メモリに持つコミットの列を読む。
package fake

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	fetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Browser は port.SourceBrowser のフェイク実装。
type Browser struct {
	repo *fetcherfake.Repository
}

var _ port.SourceBrowser = Browser{}

// New は、repo のコミットの列を読む Browser を返す。
func New(repo *fetcherfake.Repository) Browser {
	return Browser{repo: repo}
}

// ReadFile は port.SourceBrowser を満たす。
func (b Browser) ReadFile(_ context.Context, src domain.ResolvedSource, path string) ([]byte, error) {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return nil, err
	}
	history, err := b.repo.History(src.Commit)
	if err != nil {
		return nil, err
	}
	content, ok := history[len(history)-1].Files[p]
	if !ok {
		return nil, fmt.Errorf("fake browser: file %q: %w", p, domain.ErrNotFound)
	}
	return []byte(content), nil
}

// ListDir は port.SourceBrowser を満たす。コミットのファイルのパスから、dir の直下のファイルとディレクトリを作る。
func (b Browser) ListDir(_ context.Context, src domain.ResolvedSource, dir string) ([]domain.DirEntry, error) {
	d, err := domain.CleanRepoDir(dir)
	if err != nil {
		return nil, err
	}
	history, err := b.repo.History(src.Commit)
	if err != nil {
		return nil, err
	}
	prefix := ""
	if d != "" {
		prefix = d + "/"
	}
	dirs := map[string]bool{}
	for p := range history[len(history)-1].Files {
		rest, ok := strings.CutPrefix(p, prefix)
		if !ok {
			continue
		}
		name, _, isDir := strings.Cut(rest, "/")
		dirs[name] = dirs[name] || isDir
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf("fake browser: directory %q: %w", d, domain.ErrNotFound)
	}
	entries := make([]domain.DirEntry, 0, len(dirs))
	for name, isDir := range dirs {
		entries = append(entries, domain.DirEntry{Name: name, Dir: isDir})
	}
	slices.SortFunc(entries, func(a, b domain.DirEntry) int { return strings.Compare(a.Name, b.Name) })
	return entries, nil
}

// Permalink は port.SourceBrowser を満たす。
func (b Browser) Permalink(src domain.ResolvedSource, path string, line int) (string, error) {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return "", err
	}
	return src.RemoteURL + "/blob/" + src.Commit + "/" + p + "#L" + strconv.Itoa(line), nil
}

// LineHistory は port.SourceBrowser を満たす。行の中身が1つ前のコミットと違うコミットを、新しいものから返す。
func (b Browser) LineHistory(_ context.Context, src domain.ResolvedSource, path string, line int) ([]domain.Commit, error) {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return nil, err
	}
	history, err := b.repo.History(src.Commit)
	if err != nil {
		return nil, err
	}
	var out []domain.Commit
	for j := len(history) - 1; j >= 0; j-- {
		cur, ok := lineOf(history[j].Files, p, line)
		if !ok {
			break
		}
		prev, prevOK := "", false
		if j > 0 {
			prev, prevOK = lineOf(history[j-1].Files, p, line)
		}
		if !prevOK || prev != cur {
			out = append(out, history[j].Commit)
		}
	}
	return out, nil
}

func lineOf(files map[string]string, path string, line int) (string, bool) {
	content, ok := files[path]
	if !ok {
		return "", false
	}
	lines := strings.Split(content, "\n")
	if line < 1 || line > len(lines) {
		return "", false
	}
	return lines[line-1], true
}
