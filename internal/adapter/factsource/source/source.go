// Package source は、port.FactSource の、取り出したソースのディレクトリを読む実装。ファイルがあるかと中身、Kubernetes の
// バージョンを調べる。ほかの定義の表だけが使う事実（gopls の読ませ方の links など）は、読み方を Reader で足す。
package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"syscall"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "source"

// maxFileSize は、値にするファイルの大きさの上限。条件に書くファイル（ビルドのスクリプト、go.mod など）は数十 KB。
const maxFileSize = 1 << 20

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
	locate  Locate
	readers []Reader
}

var _ port.FactSource = Source{}

// New は、locate の返すディレクトリを読む Source を返す。readers は、足す事実の種類とその読み方。
func New(locate Locate, readers ...Reader) (Source, error) {
	if locate == nil {
		return Source{}, fmt.Errorf("source facts: no locate: %w", domain.ErrInvalidArgument)
	}
	return Source{locate: locate, readers: slices.Clone(readers)}, nil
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
	case k == domain.FactKubeVersion:
		v, err := domain.ReadKubeVersion(
			func(path string) ([]byte, error) { return read(root, path) },
			func(dir string) ([]domain.DirEntry, error) { return list(root, dir) },
		)
		if err != nil {
			return "", err
		}
		return v.String(), nil
	case kind == domain.FactFile:
		path, err := domain.CleanRepoPath(subject)
		if err != nil {
			return "", err
		}
		b, err := read(root, path)
		return string(b), err
	}
	i := slices.IndexFunc(s.readers, func(r Reader) bool { return r.Kind == kind })
	if i < 0 || subject == "" {
		return "", fmt.Errorf("%q is not a fact of a source", k)
	}
	value, ok, err := s.readers[i].Read(root.FS(), k)
	if err == nil && !ok {
		return "", fmt.Errorf("%s: %w", k, domain.ErrNotFound)
	}
	return value, err
}

// read は、path の中身を返す。ディレクトリなら空を返す。
func read(root *os.Root, path string) ([]byte, error) {
	f, err := root.Open(path)
	if err != nil {
		return nil, notFound(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return nil, err
	}
	if info.Size() > maxFileSize {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, maxFileSize)
	}
	return io.ReadAll(io.LimitReader(f, maxFileSize))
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

// notFound は、ファイルがない誤りを domain.ErrNotFound に直す。
func notFound(err error) error {
	// ENOTDIR は、途中のパスがディレクトリでなくファイルのとき。
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return fmt.Errorf("%w: %w", domain.ErrNotFound, err)
	}
	return err
}
