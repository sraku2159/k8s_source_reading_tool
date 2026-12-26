// Package source は、port.FactSource の、取り出したソースのディレクトリを読む実装。ファイルがあるかと中身、Kubernetes の
// バージョンを調べる。ほかの定義の表だけが使う事実（gopls の読ませ方の links など）は、読み方を Reader で足す。
package source

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"syscall"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcefacts"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "source"

// Locate は、target のソースを取り出したディレクトリの絶対パスを返す。まだ取り出していなければ domain.ErrNotReady を包む。
type Locate func(ctx context.Context, target domain.FactTarget) (string, error)

// Reader は、ソースから読む事実の種類を1つ足す。
type Reader struct {
	Kind domain.FactKind
	// Read は、事実 key の値を tree から読む。なければ ok を false にする。
	Read func(tree fs.FS, key domain.FactKey) (value string, ok bool, err error)
}

// Source は port.FactSource の実装。
type Source struct {
	locate Locate
	// kubeVersions は、Kubernetes のバージョンの、いまの読み方を返す。
	kubeVersions func() domain.KubeVersionRules
	readers      []Reader
}

var _ port.FactSource = Source{}

// New は、locate の返すディレクトリを読む Source を返す。kubeVersions は Kubernetes のバージョンの、いまの読み方を返す関数、readers は
// 足す事実の種類とその読み方。
func New(locate Locate, kubeVersions func() domain.KubeVersionRules, readers ...Reader) (Source, error) {
	if locate == nil || kubeVersions == nil {
		return Source{}, fmt.Errorf("source facts: locate and kubeVersions are required: %w", domain.ErrInvalidArgument)
	}
	return Source{locate: locate, kubeVersions: kubeVersions, readers: slices.Clone(readers)}, nil
}

// Kinds は port.FactSource を満たす。
func (s Source) Kinds() []domain.FactKind {
	kinds := []domain.FactKind{domain.FactFile, domain.FactKube}
	for _, r := range s.readers {
		kinds = append(kinds, r.Kind)
	}
	return kinds
}

// Facts は port.FactSource を満たす。
func (s Source) Facts(ctx context.Context, target domain.FactTarget, keys []domain.FactKey) (domain.Facts, error) {
	if err := ctx.Err(); err != nil {
		return domain.Facts{}, err
	}
	if len(keys) == 0 {
		return domain.Facts{}, nil
	}
	dir, err := s.locate(ctx, target)
	if err != nil {
		return domain.Facts{}, fmt.Errorf("source facts: locate %s: %w", target.Component, err)
	}
	return s.read(dir, keys)
}

// FileFacts は、ソースを取り出したディレクトリ dir から、keys の file:<パス> の事実を読む。コンポーネントの対象（domain.FactTarget）が
// なくても読めるので、ビルドの計画を作るときに使う。ほかの種類の事実は「分からなかった」にする。
func FileFacts(dir string, keys []domain.FactKey) (domain.Facts, error) {
	return Source{}.read(dir, keys)
}

// read は、ディレクトリ dir から keys の事実を読む。
func (s Source) read(dir string, keys []domain.FactKey) (domain.Facts, error) {
	// os.Root は、ディレクトリの外へ出るパスとシンボリックリンクを開かない。
	root, err := os.OpenRoot(dir)
	if err != nil {
		return domain.Facts{}, fmt.Errorf("source facts: %w", err)
	}
	defer root.Close()
	var out domain.Facts
	for _, k := range keys {
		value, err := s.fact(root, k)
		switch {
		case err == nil:
			out.Set(k, value)
		case errors.Is(err, domain.ErrNotFound):
			out.SetAbsent(k)
		default:
			out.SetUnknown(k, err.Error())
		}
	}
	return out, nil
}

// fact は、事実 k の値を root から読む。なければ domain.ErrNotFound を包んで返す。
func (s Source) fact(root *os.Root, k domain.FactKey) (string, error) {
	kind, subject := k.Split()
	switch {
	case k == domain.FactKubeVersion && s.kubeVersions != nil:
		v, err := s.kubeVersions().Read(
			func(path string) ([]byte, error) {
				b, err := root.ReadFile(path)
				return b, notFound(err)
			},
			func(dir string) ([]domain.DirEntry, error) { return list(root, dir) },
		)
		if err != nil {
			return "", err
		}
		return v.String(), nil
	case kind == domain.FactFile:
		return found(sourcefacts.Files(root.FS())(k))
	}
	i := slices.IndexFunc(s.readers, func(r Reader) bool { return r.Kind == kind })
	if i < 0 || subject == "" {
		return "", fmt.Errorf("%q is not a fact of a source", k)
	}
	return found(s.readers[i].Read(root.FS(), k))
}

// found は、ない事実（ok が false）を domain.ErrNotFound にする。
func found(value string, ok bool, err error) (string, error) {
	if err == nil && !ok {
		return "", domain.ErrNotFound
	}
	return value, err
}

func list(root *os.Root, dir string) ([]domain.DirEntry, error) {
	if dir == "" {
		dir = "."
	}
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return nil, notFound(err)
	}
	out := make([]domain.DirEntry, len(entries))
	for i, e := range entries {
		out[i] = domain.DirEntry{Name: e.Name(), Dir: e.IsDir()}
	}
	return out, nil
}

// notFound は、ファイルがないエラーを domain.ErrNotFound に直す。
func notFound(err error) error {
	// ENOTDIR は、途中のパスがディレクトリでなくファイルのとき。
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return fmt.Errorf("%w: %w", domain.ErrNotFound, err)
	}
	return err
}
