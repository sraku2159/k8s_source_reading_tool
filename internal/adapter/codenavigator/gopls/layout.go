package gopls

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// 参照先のソースは、書かれた時期によって gopls に読ませる形が違う（docs/decisions/0035-version-differences.md、#805）。
//
//   - モジュールモード: 作業ツリーをそのまま開く。go.work のある Kubernetes（v1.30 から）と、vendor/ のない etcd（3.5 から）。
//   - GOPATH モード: GOPATH の src/<import パス> に作業ツリーへのシンボリックリンクを置き、GO111MODULE=off で開く。古い
//     Kubernetes のビルドと同じ形（https://github.com/kubernetes/kubernetes/blob/v1.25.0/hack/lib/init.sh#L25-L29）。
//     新しい go コマンドは、古い go.mod と vendor/modules.txt を矛盾とみなして読まない（v1.20.0、etcd 3.4.13）。読めても、
//     vendor/k8s.io からシンボリックリンクで指す staging のモジュールを別々に開くので、参照の一覧が1つのモジュールの中に
//     限られる（v1.15.0）。

// layout は、作業ツリーのファイルを gopls にどのパスで読ませるか。
type layout struct {
	// dir は、gopls が開くディレクトリ（絶対パス）。
	dir string
	// env は、gopls のプロセスに足す環境変数。
	env []string
	// mounts は、gopls に読ませるパスと作業ツリーの中のディレクトリの対応。gopls が返したパスには、前から順に当てはめる。
	mounts []mount
}

// mount は、作業ツリーのディレクトリ tree（/ 区切りの相対パス。"" は直下）が、gopls には絶対パス at で見えること。
type mount struct{ at, tree string }

// path は、作業ツリーのファイル file（/ 区切りの相対パス）を gopls に開かせる絶対パスを返す。file を含むディレクトリの
// うち、いちばん深いものの対応を使う（staging/src/k8s.io/api/… は、vendor/k8s.io/api のリンクを通したパスになる）。
func (l layout) path(file string) string {
	best, bestRest := mount{at: l.dir}, file
	for _, m := range l.mounts {
		if rest, ok := cutDir(file, m.tree); ok && len(rest) < len(bestRest) {
			best, bestRest = m, rest
		}
	}
	return filepath.Join(best.at, filepath.FromSlash(bestRest))
}

// paths は、gopls から file が見えるパスをすべて返す。先頭は path。GOPATH モードの gopls は、staging のファイルを
// vendor/ のリンクを通したパスと、staging/ のパスの両方で読む。
func (l layout) paths(file string) []string {
	out := []string{l.path(file)}
	if direct := filepath.Join(l.dir, filepath.FromSlash(file)); direct != out[0] {
		out = append(out, direct)
	}
	return out
}

// file は、gopls が返した絶対パス abs の、作業ツリーの中の相対パス（/ 区切り）を返す。作業ツリーの外なら ok を false に
// する。
func (l layout) file(abs string) (string, bool) {
	for _, m := range l.mounts {
		if rel, ok := relInside(m.at, abs); ok {
			return path.Join(m.tree, rel), true
		}
	}
	return "", false
}

// cutDir は、file が dir（"" は直下）の中にあれば、dir からの相対パスを返す。
func cutDir(file, dir string) (string, bool) {
	if dir == "" {
		return file, true
	}
	return strings.CutPrefix(file, dir+"/")
}

// newLayout は、作業ツリー root（シンボリックリンクを解いた絶対パス）の読ませ方を決める。GOPATH モードなら、
// gopathDir の下に作業ツリーごとの GOPATH を作る。作業ツリーには何も書かない。
func newLayout(root, gopathDir string) (layout, error) {
	tree := os.DirFS(root)
	p, ok, err := planGOPATH(tree)
	if err != nil {
		return layout{}, err
	}
	if !ok {
		return layout{dir: root, mounts: []mount{{at: root}}}, nil
	}
	if gopathDir == "" {
		return layout{}, errors.New("GOPATHDir is empty, but the source has to be read in GOPATH mode")
	}
	links, err := vendorLinks(tree)
	if err != nil {
		return layout{}, err
	}
	sum := sha256.Sum256([]byte(root + "\x00" + p.link + "\x00" + p.target))
	gopath := filepath.Join(gopathDir, hex.EncodeToString(sum[:8]))
	if err := ensureSymlink(filepath.Join(root, filepath.FromSlash(p.target)), filepath.Join(gopath, filepath.FromSlash(p.link))); err != nil {
		return layout{}, err
	}
	return p.layout(gopath, links), nil
}

// gopathPlan は、GOPATH モードで読むときの GOPATH の形。
type gopathPlan struct {
	importPath string // 作業ツリーの直下のパッケージの import パス
	link       string // GOPATH の中に置くシンボリックリンク（/ 区切りの相対パス）
	target     string // link が指す、作業ツリーの中のディレクトリ（"" は直下）
}

// layout は、GOPATH を gopath に置いたときの layout を返す。links は vendorLinks の答え。
func (p gopathPlan) layout(gopath string, links []mount) layout {
	dir := filepath.Join(gopath, "src", filepath.FromSlash(p.importPath))
	mounts := make([]mount, 0, len(links)+2)
	for _, l := range links {
		mounts = append(mounts, mount{at: filepath.Join(dir, filepath.FromSlash(l.at)), tree: l.tree})
	}
	mounts = append(mounts, mount{at: dir})
	if p.target != "" {
		mounts = append(mounts, mount{at: filepath.Join(gopath, filepath.FromSlash(p.link)), tree: p.target})
	}
	return layout{
		dir: dir,
		// GOFLAGS に -mod があると、GOPATH モードの go コマンドは誤りにするので空にする。
		env:    []string{"GO111MODULE=off", "GOPATH=" + gopath, "GOFLAGS="},
		mounts: mounts,
	}
}

// gopathRules は、GOPATH モードで読むソースの見分け方を、試す順に並べた表。どれにも合わなければモジュールモードで読む。
// バージョンの番号ではなく、作業ツリーにあるもので分ける。書き方が増えたら、ここに1行足す。
var gopathRules = []func(tree fs.FS) (gopathPlan, bool, error){
	planCmdVendor,
	planVendor,
}

// planGOPATH は、作業ツリー tree を GOPATH モードで読むなら、その形を返す。
func planGOPATH(tree fs.FS) (gopathPlan, bool, error) {
	for _, rule := range gopathRules {
		if p, ok, err := rule(tree); err != nil || ok {
			return p, ok, err
		}
	}
	return gopathPlan{}, false, nil
}

// planCmdVendor は、依存を cmd/vendor に置く etcd（3.3 以前）の形を返す。cmd/vendor の中に作業ツリーへのリンクが
// あり、etcd のビルドは cmd/vendor を GOPATH の src にする
// （https://github.com/etcd-io/etcd/blob/v3.3.10/build#L47-L57）。
func planCmdVendor(tree fs.FS) (gopathPlan, bool, error) {
	const importPath, vendor = "github.com/coreos/etcd", "cmd/vendor"
	ok, err := exists(tree, vendor+"/"+importPath)
	return gopathPlan{importPath: importPath, link: "src", target: vendor}, ok, err
}

// planVendor は、go.work がなく、新しい go コマンドがモジュールモードで読めない vendor/ を持つソース（Kubernetes の
// v1.29 以前、etcd 3.4）の形を返す。
func planVendor(tree fs.FS) (gopathPlan, bool, error) {
	old, err := hasOldVendor(tree)
	if err != nil || !old {
		return gopathPlan{}, false, err
	}
	importPath, err := rootImportPath(tree)
	if err != nil || importPath == "" {
		return gopathPlan{}, false, err
	}
	return gopathPlan{importPath: importPath, link: "src/" + importPath}, true, nil
}

// hasOldVendor は、vendor/ がモジュールモードの新しい go コマンドに合わないことを返す。go.work がなく、vendor/ に
// staging へのリンクがあるか、vendor/modules.txt に「## explicit」（Go 1.14 から）がないとき。
func hasOldVendor(tree fs.FS) (bool, error) {
	if ok, err := exists(tree, "vendor"); err != nil || !ok {
		return false, err
	}
	if ok, err := exists(tree, "go.work"); err != nil || ok {
		return false, err
	}
	links, err := vendorLinks(tree)
	if err != nil || len(links) > 0 {
		return len(links) > 0, err
	}
	modules, err := readOptional(tree, "vendor/modules.txt")
	return !bytes.Contains(modules, []byte("\n## explicit")), err
}

// rootImportPath は、作業ツリーの直下の import パスを、go.mod の module の行から返す。go.mod のない Kubernetes
// （v1.14 以前）は、ビルドのスクリプトの KUBE_GO_PACKAGE の値にする
// （https://github.com/kubernetes/kubernetes/blob/v1.14.0/hack/lib/golang.sh#L18）。どちらもなければ "" を返す。
func rootImportPath(tree fs.FS) (string, error) {
	for _, r := range []struct{ file, prefix string }{
		{"go.mod", "module "},
		{"hack/lib/golang.sh", "readonly KUBE_GO_PACKAGE="},
	} {
		b, err := readOptional(tree, r.file)
		if err != nil {
			return "", err
		}
		for s := bufio.NewScanner(bytes.NewReader(b)); s.Scan(); {
			v, ok := strings.CutPrefix(s.Text(), r.prefix)
			if !ok {
				continue
			}
			v, _, _ = strings.Cut(v, "//")
			v = strings.Trim(strings.TrimSpace(v), `"`)
			if !fs.ValidPath(v) || v == "." {
				return "", fmt.Errorf("%s: invalid import path %q", r.file, v)
			}
			return v, nil
		}
	}
	return "", nil
}

// vendorLinks は、vendor/<ホスト>/<名前> のうち、作業ツリーの中のディレクトリを指すシンボリックリンクを、リンクの名前の
// 順に返す（Kubernetes の vendor/k8s.io/api から staging/src/k8s.io/api など）。at は作業ツリーからの相対パス。
func vendorLinks(tree fs.FS) ([]mount, error) {
	names, err := fs.Glob(tree, "vendor/*/*")
	if err != nil {
		return nil, err
	}
	var out []mount
	for _, name := range names {
		info, err := fs.Lstat(tree, name)
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			continue
		}
		dest, err := fs.ReadLink(tree, name)
		if err != nil {
			return nil, err
		}
		target := path.Join(path.Dir(name), filepath.ToSlash(dest))
		if path.IsAbs(filepath.ToSlash(dest)) || !fs.ValidPath(target) || target == "." {
			continue // 作業ツリーの外か、直下を指すリンク
		}
		out = append(out, mount{at: name, tree: target})
	}
	slices.SortFunc(out, func(a, b mount) int { return strings.Compare(a.at, b.at) })
	return out, nil
}

// exists は、name（ディレクトリかファイル）が tree にあることを返す。
func exists(tree fs.FS, name string) (bool, error) {
	_, err := fs.Stat(tree, name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// readOptional は、name の中身を返す。なければ空を返す。
func readOptional(tree fs.FS, name string) ([]byte, error) {
	b, err := fs.ReadFile(tree, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// ensureSymlink は、link を target へのシンボリックリンクにする。すでに同じリンクがあれば何もしない。
func ensureSymlink(target, link string) error {
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return err
	}
	err := os.Symlink(target, link)
	if errors.Is(err, fs.ErrExist) {
		if got, readErr := os.Readlink(link); readErr == nil && got == target {
			return nil
		}
	}
	return err
}
