// Package fake は port.SourceRepository の偽の実装。コミットの列をメモリに持つ。
// CheckoutWorkTree で、手元の作業ツリーを模したディレクトリを1つ持てる。
package fake

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

type snapshot struct {
	commit domain.Commit
	files  map[string]string
}

// Repository は port.SourceRepository の偽の実装。
type Repository struct {
	location  string
	remoteURL string

	mu      sync.Mutex
	commits []snapshot // 古いものから順
	refs    map[string]string
	// workTree と head は、CheckoutWorkTree で作った作業ツリーのパスと HEAD のコミット。
	workTree string
	head     string
}

var _ port.SourceRepository = (*Repository)(nil)

// New は、location（SourceSpec.Location）で指定され、permalink に remoteURL を使うリポジトリを返す。
func New(location, remoteURL string) *Repository {
	return &Repository{location: location, remoteURL: strings.TrimSuffix(remoteURL, "/"), refs: map[string]string{}}
}

// Commit は、files を中身とするコミットを足す。refs（ブランチやタグ）はこのコミットを指すようにする。
func (r *Repository) Commit(c domain.Commit, files map[string]string, refs ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := make(map[string]string, len(files))
	for k, v := range files {
		copied[k] = v
	}
	r.commits = append(r.commits, snapshot{commit: c, files: copied})
	for _, ref := range refs {
		r.refs[ref] = c.Hash
	}
}

func (r *Repository) index(hash string) int {
	for i, s := range r.commits {
		if s.commit.Hash == hash {
			return i
		}
	}
	return -1
}

func (r *Repository) snapshot(src domain.ResolvedSource) (int, error) {
	i := r.index(src.Commit)
	if i < 0 {
		return -1, fmt.Errorf("fake repository: commit %q: %w", src.Commit, domain.ErrNotFound)
	}
	return i, nil
}

// CheckoutWorkTree は、ref のコミットのファイルを dir（絶対パス）に書き出し、dir をこのリポジトリの作業ツリーにする。
// 作業ツリーは SourceSpec{Location: dir, WorkingTree: true} で解決できる。dir のファイルは、テストが書き換えてよい。
func (r *Repository) CheckoutWorkTree(dir, ref string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("fake repository: working tree %q is not an absolute path", dir)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	hash, ok := r.refs[ref]
	if !ok && r.index(ref) >= 0 {
		hash, ok = ref, true
	}
	if !ok {
		return fmt.Errorf("fake repository: ref %q: %w", ref, domain.ErrNotFound)
	}
	if err := writeFiles(dir, r.commits[r.index(hash)].files); err != nil {
		return err
	}
	r.workTree, r.head = filepath.Clean(dir), hash
	return nil
}

// dirty は、作業ツリーのファイルが HEAD のコミットと違うか（変更、削除、追加）を返す。r.mu を持った状態で呼ぶ。
func (r *Repository) dirty() (bool, error) {
	files := r.commits[r.index(r.head)].files
	seen := 0
	changed := false
	err := filepath.WalkDir(r.workTree, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || changed {
			return err
		}
		rel, err := filepath.Rel(r.workTree, path)
		if err != nil {
			return err
		}
		want, tracked := files[filepath.ToSlash(rel)]
		if !tracked {
			changed = true
			return nil
		}
		seen++
		got, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		changed = string(got) != want
		return nil
	})
	if err != nil {
		return false, err
	}
	return changed || seen != len(files), nil
}

// Resolve は port.SourceRepository を満たす。
func (r *Repository) Resolve(_ context.Context, spec domain.SourceSpec) (domain.ResolvedSource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if spec.WorkingTree {
		if r.workTree == "" || filepath.Clean(spec.Location) != r.workTree {
			return domain.ResolvedSource{}, fmt.Errorf("fake repository: working tree %q: %w", spec.Location, domain.ErrNotFound)
		}
		dirty, err := r.dirty()
		if err != nil {
			return domain.ResolvedSource{}, err
		}
		return domain.ResolvedSource{Spec: spec, Commit: r.head, RemoteURL: r.remoteURL, WorkTree: r.workTree, Dirty: dirty}, nil
	}
	if spec.Location != r.location {
		return domain.ResolvedSource{}, fmt.Errorf("fake repository: location %q: %w", spec.Location, domain.ErrNotFound)
	}
	hash, ok := r.refs[spec.Ref]
	if !ok && r.index(spec.Ref) >= 0 {
		hash, ok = spec.Ref, true
	}
	if !ok {
		return domain.ResolvedSource{}, fmt.Errorf("fake repository: ref %q: %w", spec.Ref, domain.ErrNotFound)
	}
	return domain.ResolvedSource{Spec: spec, Commit: hash, RemoteURL: r.remoteURL}, nil
}

// Fetch は port.SourceRepository を満たす。コミットのファイルを上書きで書き出すので、前に取り出したディレクトリにも
// そのまま取り出せる。コミットにないファイルは残す。
func (r *Repository) Fetch(_ context.Context, src domain.ResolvedSource, destination string) error {
	if src.WorkTree != "" {
		return fmt.Errorf("fake repository: working tree %q is used as is and is not fetched", src.WorkTree)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	i, err := r.snapshot(src)
	if err != nil {
		return err
	}
	return writeFiles(destination, r.commits[i].files)
}

func writeFiles(destination string, files map[string]string) error {
	for p, content := range files {
		dst := filepath.Join(destination, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// ReadFile は port.SourceRepository を満たす。
func (r *Repository) ReadFile(_ context.Context, src domain.ResolvedSource, path string) ([]byte, error) {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	i, err := r.snapshot(src)
	if err != nil {
		return nil, err
	}
	content, ok := r.commits[i].files[p]
	if !ok {
		return nil, fmt.Errorf("fake repository: file %q: %w", p, domain.ErrNotFound)
	}
	return []byte(content), nil
}

// Permalink は port.SourceRepository を満たす。
func (r *Repository) Permalink(src domain.ResolvedSource, path string, line int) (string, error) {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return "", err
	}
	return src.RemoteURL + "/blob/" + src.Commit + "/" + p + "#L" + strconv.Itoa(line), nil
}

// LineHistory は port.SourceRepository を満たす。行の中身が1つ前のコミットと違うコミットを、新しいものから返す。
func (r *Repository) LineHistory(_ context.Context, src domain.ResolvedSource, path string, line int) ([]domain.Commit, error) {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	i, err := r.snapshot(src)
	if err != nil {
		return nil, err
	}
	var out []domain.Commit
	for j := i; j >= 0; j-- {
		cur, ok := lineOf(r.commits[j].files, p, line)
		if !ok {
			break
		}
		prev, prevOK := "", false
		if j > 0 {
			prev, prevOK = lineOf(r.commits[j-1].files, p, line)
		}
		if !prevOK || prev != cur {
			out = append(out, r.commits[j].commit)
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
