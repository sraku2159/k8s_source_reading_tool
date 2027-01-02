// Package golang は port.LibrarySource の本物の実装。Go のインストール先（GOROOT）の標準ライブラリと、モジュールキャッシュ
// （GOMODCACHE）の外部のモジュールのソースを、ファイルから読む。書き込みはしない。
//
// 読むのは、GOROOT の src の下と、モジュールキャッシュのモジュールの下だけ。シンボリックリンクは解いてから確かめるので、
// リンクを通してほかの場所のファイルを読むこともない。
package golang

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "golang"

// Config は Source の設定。パスはどれも絶対パス。
type Config struct {
	// Installs は、Go をバージョンごとに入れるディレクトリ（mise の installs/go など）。この直下のディレクトリを GOROOT とみなす。
	Installs []string
	// Roots は、そのほかの GOROOT。
	Roots []string
	// ModCache はモジュールキャッシュ（GOMODCACHE）。空なら、モジュールのファイルは手に入らない。
	ModCache string
	// Download は、モジュール module のバージョン version を ModCache に置く。nil なら、ModCache にないモジュールを取りに行かない。
	Download func(ctx context.Context, module, version string) error
}

// Dirs は、ライブラリのファイルを置くディレクトリ。
func (c Config) Dirs() []string {
	dirs := slices.Concat(c.Installs, c.Roots)
	if c.ModCache != "" {
		dirs = append(dirs, c.ModCache)
	}
	return dirs
}

// Source は port.LibrarySource の実装。
type Source struct {
	cfg Config

	mu sync.Mutex
	// repositories は、モジュールのパスとバージョンから、そのソースを置いたリポジトリ。キャッシュの中身は変わらないので覚えておく。
	repositories map[string]repository
}

var _ port.LibrarySource = (*Source)(nil)

// New は Source を返す。相対パスの設定には domain.ErrInvalidPath を返す。
func New(cfg Config) (*Source, error) {
	for _, d := range cfg.Dirs() {
		if !filepath.IsAbs(d) {
			return nil, fmt.Errorf("go library source: directory %q is not an absolute path: %w", d, domain.ErrInvalidPath)
		}
	}
	return &Source{cfg: cfg, repositories: map[string]repository{}}, nil
}

// Locate は port.LibrarySource を満たす。
func (s *Source) Locate(ctx context.Context, file string) (domain.LibraryFile, error) {
	if !filepath.IsAbs(file) || strings.ContainsRune(file, 0) {
		return domain.LibraryFile{}, notLibrary(file)
	}
	clean := filepath.Clean(file)
	if m, ok := parseModuleFile(s.moduleRel(clean)); ok {
		return s.locateModule(ctx, m)
	}
	return s.locateStandard(clean)
}

// notLibrary は、ライブラリのファイルでないことを表すエラー。ファイルがあるかどうかは伝えない。
func notLibrary(file string) error {
	return fmt.Errorf("go library source: %q is not a file of a Go library: %w", file, domain.ErrInvalidPath)
}

func missing(what string) error {
	return fmt.Errorf("go library source: %s: %w", what, domain.ErrNotFound)
}

// defaultModCache は、GOMODCACHE を決めていないときのモジュールキャッシュの、GOPATH からの相対パス。
const defaultModCache = "/pkg/mod/"

// moduleRel は、モジュールのファイルの絶対パス file の、モジュールキャッシュからの相対パス（/ 区切り）を返す。モジュール
// キャッシュの外のパスは、別の場所にあったモジュールキャッシュのものとみなして、/pkg/mod/ のあとを返す（モジュールキャッシュを
// 共有ボリュームに移す前のビルドは、ビルドのコンテナの /root/go/pkg/mod を使っていた）。どちらでもなければ空を返す。
func (s *Source) moduleRel(file string) string {
	slash := filepath.ToSlash(file)
	if s.cfg.ModCache != "" {
		if rel, ok := strings.CutPrefix(slash, filepath.ToSlash(filepath.Clean(s.cfg.ModCache))+"/"); ok {
			return rel
		}
	}
	_, rel, _ := strings.Cut(slash, defaultModCache)
	return rel
}

// moduleFile は、モジュールキャッシュの中のファイル。escaped は、キャッシュのディレクトリの名前に使う形のモジュールのパス。
type moduleFile struct{ escaped, module, version, path string }

// parseModuleFile は、モジュールキャッシュからの相対パス rel（<モジュールのパス>@<バージョン>/<ファイル>）を分ける。
// 大文字は ! と小文字で書かれている（https://go.dev/ref/mod#module-cache）。形が違えば ok を false にする。
func parseModuleFile(rel string) (moduleFile, bool) {
	dir, after, ok := strings.Cut(rel, "@")
	if !ok || dir == "" {
		return moduleFile{}, false
	}
	version, file, ok := strings.Cut(after, "/")
	module, unescaped := unescape(dir)
	realVersion, versionOK := unescape(version)
	if !ok || !unescaped || !versionOK || !fs.ValidPath(dir) || !fs.ValidPath(file) || file == "." || !strings.HasPrefix(version, "v") {
		return moduleFile{}, false
	}
	first, _, _ := strings.Cut(module, "/")
	if !strings.Contains(first, ".") || strings.HasPrefix(first, "-") {
		return moduleFile{}, false
	}
	return moduleFile{escaped: dir, module: module, version: realVersion, path: file}, true
}

// unescape は、モジュールキャッシュのディレクトリの名前の !x を大文字の X に戻す。
func unescape(s string) (string, bool) {
	var b strings.Builder
	bang := false
	for _, r := range s {
		switch {
		case r > unicode.MaxASCII || unicode.IsSpace(r) || unicode.IsControl(r) || unicode.IsUpper(r):
			return "", false
		case bang:
			if r < 'a' || r > 'z' {
				return "", false
			}
			b.WriteRune(unicode.ToUpper(r))
			bang = false
		case r == '!':
			bang = true
		default:
			b.WriteRune(r)
		}
	}
	return b.String(), !bang
}

// toolchainModule は、go コマンドが自分で取ってきた Go を、モジュールキャッシュに置くときのモジュール
// （https://go.dev/doc/toolchain#src）。中身は GOROOT と同じ。
const toolchainModule = "golang.org/toolchain"

func (s *Source) locateModule(ctx context.Context, m moduleFile) (domain.LibraryFile, error) {
	what := fmt.Sprintf("%s@%s/%s", m.module, m.version, m.path)
	if s.cfg.ModCache == "" {
		return domain.LibraryFile{}, missing(what)
	}
	root := filepath.Join(s.cfg.ModCache, filepath.FromSlash(m.escaped)+"@"+escape(m.version))
	file := filepath.Join(root, filepath.FromSlash(m.path))
	if m.module == toolchainModule {
		return s.standardIn(root, file)
	}
	if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) && s.cfg.Download != nil {
		if err := s.cfg.Download(ctx, m.module, m.version); err != nil {
			if ctx.Err() != nil {
				return domain.LibraryFile{}, ctx.Err()
			}
			return domain.LibraryFile{}, fmt.Errorf("%w (download: %w)", missing(what), err)
		}
	}
	if err := regularInside(root, file); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return domain.LibraryFile{}, missing(what)
		}
		return domain.LibraryFile{}, notLibrary(file)
	}
	return domain.LibraryFile{File: file, Module: m.module, Version: m.version, Path: m.path}, nil
}

// escape は、モジュールキャッシュのディレクトリの名前で、大文字を ! と小文字にする。
func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsUpper(r) {
			b.WriteByte('!')
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// locateStandard は、標準ライブラリのファイル file を探す。file がどの GOROOT の下にもなければ、シンボリックリンクを解いたパスで
// 探し直す（Go 1.9 以前のビルドが、ソースのディレクトリに作る専用の GOROOT は、中身が共有の Go へのシンボリックリンク）。
func (s *Source) locateStandard(file string) (domain.LibraryFile, error) {
	if root, ok := s.goRootOf(file); ok {
		return s.standardIn(root, file)
	}
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		return domain.LibraryFile{}, notLibrary(file)
	}
	if root, ok := s.goRootOf(real); ok {
		return s.standardIn(root, real)
	}
	return domain.LibraryFile{}, notLibrary(file)
}

// goRootOf は、file を含む GOROOT を返す。設定したディレクトリは、シンボリックリンクを解いたパスでも比べる。
func (s *Source) goRootOf(file string) (string, bool) {
	for _, r := range s.cfg.Roots {
		for _, root := range withReal(r) {
			if _, ok := relInside(root, file); ok {
				return root, true
			}
		}
	}
	for _, d := range s.cfg.Installs {
		for _, installs := range withReal(d) {
			if rel, ok := relInside(installs, file); ok {
				version, _, _ := strings.Cut(rel, "/")
				return filepath.Join(installs, version), true
			}
		}
	}
	return "", false
}

// withReal は、dir と、シンボリックリンクを解いた dir を返す。同じなら1つだけ返す。
func withReal(dir string) []string {
	clean := filepath.Clean(dir)
	real, err := filepath.EvalSymlinks(clean)
	if err != nil || real == clean {
		return []string{clean}
	}
	return []string{clean, real}
}

// relInside は、file が dir の下にあれば、dir からの相対パス（/ 区切り）を返す。
func relInside(dir, file string) (string, bool) {
	rel, ok := strings.CutPrefix(filepath.ToSlash(file), strings.TrimSuffix(filepath.ToSlash(dir), "/")+"/")
	return rel, ok && rel != ""
}

// standardIn は、GOROOT root の src の下のファイル file を、標準ライブラリのファイルとして返す。
func (s *Source) standardIn(root, file string) (domain.LibraryFile, error) {
	rel, ok := relInside(filepath.Join(root, "src"), file)
	if !ok {
		return domain.LibraryFile{}, notLibrary(file)
	}
	version, err := goVersion(root)
	if err != nil {
		return domain.LibraryFile{}, missing(fmt.Sprintf("the standard library in %s is not installed", root))
	}
	if err := regularInside(filepath.Join(root, "src"), file); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return domain.LibraryFile{}, missing("go" + version + " src/" + rel)
		}
		return domain.LibraryFile{}, notLibrary(file)
	}
	return domain.LibraryFile{File: file, Version: version, Path: rel}, nil
}

// goVersion は、GOROOT root の Go のバージョン（1.26.10 の形）を、VERSION の1行目から返す。
func goVersion(root string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, "VERSION"))
	if err != nil {
		return "", err
	}
	line, _, _ := bytes.Cut(b, []byte("\n"))
	version, ok := strings.CutPrefix(strings.TrimSpace(string(line)), "go")
	if !ok || version == "" {
		return "", fmt.Errorf("unexpected VERSION %q", line)
	}
	return version, nil
}

// errOutside は、シンボリックリンクの先が、決めたディレクトリの外にあること。
var errOutside = errors.New("points outside")

// regularInside は、シンボリックリンクを解いた file が、dir の下のふつうのファイルであることを確かめる。
func regularInside(dir, file string) error {
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		return err
	}
	if _, ok := relInside(realDir, real); !ok {
		return errOutside
	}
	info, err := os.Stat(real)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errOutside
	}
	return nil
}

// ReadFile は port.LibrarySource を満たす。
func (s *Source) ReadFile(ctx context.Context, f domain.LibraryFile) ([]byte, error) {
	found, err := s.Locate(ctx, f.File)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(found.File)
	if err != nil {
		return nil, fmt.Errorf("go library source: %w", err)
	}
	return b, nil
}

// Permalink は port.LibrarySource を満たす。標準ライブラリは golang/go のタグ、モジュールは、モジュールキャッシュに残る
// 取得元の記録（.info の Origin）のリポジトリとコミットを指す。
func (s *Source) Permalink(_ context.Context, f domain.LibraryFile, line int) (string, error) {
	if line < 1 {
		return "", fmt.Errorf("go library source: line %d: %w", line, domain.ErrInvalidArgument)
	}
	if f.Module == "" {
		return githubLink("https://github.com/golang/go", "go"+f.Version, path.Join("src", f.Path), line), nil
	}
	r, err := s.repositoryOf(f.Module, f.Version)
	if err != nil {
		return "", err
	}
	file := path.Join(r.Subdir, f.Path)
	switch u, err := url.Parse(r.URL); {
	case err != nil || u.Scheme != "https" || u.User != nil || r.Hash == "":
	case u.Host == "github.com":
		return githubLink(strings.TrimSuffix(r.URL, ".git"), r.Hash, file, line), nil
	case u.Host == "go.googlesource.com":
		return fmt.Sprintf("%s/+/%s/%s#%d", strings.TrimSuffix(r.URL, "/"), url.PathEscape(r.Hash), escapePath(file), line), nil
	}
	return "", missing("the repository of " + f.Module + "@" + f.Version)
}

func githubLink(repo, ref, file string, line int) string {
	return fmt.Sprintf("%s/blob/%s/%s#L%d", strings.TrimSuffix(repo, "/"), url.PathEscape(ref), escapePath(file), line)
}

func escapePath(p string) string {
	segments := strings.Split(p, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return strings.Join(segments, "/")
}

// repository は、モジュールのソースを置いたリポジトリと、そのバージョンのコミット。Subdir は、リポジトリの中のモジュールの
// ディレクトリ。.info の Origin の形（https://go.dev/ref/mod#goproxy-protocol）。
type repository struct{ URL, Hash, Subdir string }

func (s *Source) repositoryOf(module, version string) (repository, error) {
	key := module + "@" + version
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.repositories[key]; ok {
		return r, nil
	}
	b, err := os.ReadFile(filepath.Join(s.cfg.ModCache, "cache", "download", filepath.FromSlash(escape(module)), "@v", escape(version)+".info"))
	if errors.Is(err, fs.ErrNotExist) {
		return repository{}, missing("the repository of " + key)
	}
	if err != nil {
		return repository{}, fmt.Errorf("go library source: %w", err)
	}
	var info struct{ Origin repository }
	if err := json.Unmarshal(b, &info); err != nil {
		return repository{}, fmt.Errorf("go library source: origin of %s: %w", key, err)
	}
	s.repositories[key] = info.Origin
	return info.Origin, nil
}
