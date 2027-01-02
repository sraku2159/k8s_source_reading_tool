// Package sourcepath は、追跡の実装（Delve、eBPF）が、デバッグ情報のソースの絶対パスとリポジトリからの相対パス
// （domain.Frame.File の決まり）を行き来するための関数を持つ。
package sourcepath

import (
	"debug/buildinfo"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
)

// Tree は、デバッグ情報のソースのパスと、リポジトリからの相対パスの対応。作ったあとは変わらない。
// ゼロ値は、どのパスも直さない。
type Tree struct {
	// root は、デバッグ情報のパスでのリポジトリのルート。Kubernetes の v1.29 以前は GOPATH の形の場所
	// （_output/local/go/src/k8s.io/kubernetes。リポジトリのルートへのシンボリックリンク）でビルドするので、この場所になる。
	root  string
	links []link
}

// link は、リポジトリの中のディレクトリを指すシンボリックリンク。どちらもルートからの相対パス（/ 区切り）。
type link struct {
	from, to string
}

// NewTree は、main.main のファイルのデバッグ情報のパスと、バイナリのビルドの情報（なければ nil）から Tree を作る。
// ルートは findRoot で決め、vendor のシンボリックリンクはルートのファイルを読んで集める。
func NewTree(mainFile string, info *buildinfo.BuildInfo) Tree {
	r := findRoot(mainFile, info)
	if r == "" {
		return Tree{}
	}
	return Tree{root: r, links: vendorLinks(r)}
}

// vendorLinks は、ルート root の vendor/<ドメイン>/<名前> のうち、リポジトリの中を指すシンボリックリンクを集める。
// Kubernetes の v1.29 以前は、staging/src/k8s.io のモジュールを vendor/k8s.io からのシンボリックリンクで読むので、
// デバッグ情報のパスが vendor/k8s.io/client-go/... になる
// （例: https://github.com/kubernetes/kubernetes/blob/v1.29.0/vendor/k8s.io/client-go）。
func vendorLinks(root string) []link {
	var links []link
	domains, _ := os.ReadDir(filepath.Join(root, "vendor"))
	for _, d := range domains {
		names, _ := os.ReadDir(filepath.Join(root, "vendor", d.Name()))
		for _, n := range names {
			if n.Type()&os.ModeSymlink == 0 {
				continue
			}
			target, err := os.Readlink(filepath.Join(root, "vendor", d.Name(), n.Name()))
			if err != nil || filepath.IsAbs(target) {
				continue
			}
			if to := path.Join("vendor", d.Name(), filepath.ToSlash(target)); filepath.IsLocal(to) {
				links = append(links, link{from: path.Join("vendor", d.Name(), n.Name()), to: to})
			}
		}
	}
	return links
}

// findRoot は、main.main のファイルの絶対パスから、デバッグ情報のパスを相対パスに直すときのルートを推し量る。
// ビルドは手元のリポジトリで行うので（docs/experiments/0008 の案B）、デバッグ情報のパスはそのリポジトリの絶対パスになる。
// main.main のディレクトリから上にたどって .git のあるディレクトリをルートにする。etcd のように main のモジュールが
// リポジトリの下のディレクトリにあっても、ほかのモジュール（etcd の api など）のファイルを同じルートから表せる。
// .git が見つからなければ（git archive で取り出したソース、#377）、ビルドの情報から決める。パッケージのパスと
// モジュールのパスの差からモジュールのルートを求め、ほかのモジュールを相対パス（etcd の ../api など）で replace
// していれば、それらを含むいちばん近いディレクトリまで広げる。go.work を使ったビルド（etcd の v3.7 など）なら、go.work の
// あるディレクトリまで広げる。
// ビルドの情報にモジュールがなければ（Kubernetes の v1.24 以前の GOPATH のビルド）、go.mod のあるいちばん近い
// ディレクトリにする。go.mod もなければ（Kubernetes の v1.14 以前）、依存を記録した Godeps のあるディレクトリにする
// （例: https://github.com/kubernetes/kubernetes/tree/v1.14.0/Godeps）。
// パスが絶対パスでなければ（-trimpath のビルド）、空を返し、パスを直さない。
func findRoot(mainFile string, info *buildinfo.BuildInfo) string {
	if !filepath.IsAbs(mainFile) {
		return ""
	}
	dir := filepath.Dir(mainFile)
	if repo, ok := ancestorWith(dir, ".git"); ok {
		return repo
	}
	if info == nil || info.Main.Path == "" {
		for _, name := range []string{"go.mod", "Godeps"} {
			if root, ok := ancestorWith(dir, name); ok {
				return root
			}
		}
		return dir
	}
	mod := moduleDir(dir, info)
	dirs := localReplaces(mod, info.Deps)
	if builtInWorkspace(info.Deps) {
		// go コマンドは、ビルドするディレクトリから上にたどって go.work を探す（https://go.dev/ref/mod#workspaces）。
		if ws, ok := ancestorWith(mod, "go.work"); ok {
			dirs = append(dirs, ws)
		}
	}
	return commonDir(mod, dirs...)
}

// builtInWorkspace は、go.work を使ったビルドかどうかを、依存 deps から判断する。go.work に書いたモジュールは手元のディレクトリから
// 読むので、replace がなくてもバージョンが (devel) になる。
func builtInWorkspace(deps []*debug.Module) bool {
	return slices.ContainsFunc(deps, func(d *debug.Module) bool { return d.Replace == nil && d.Version == "(devel)" })
}

// ancestorWith は、dir から上にたどって、name のファイルかディレクトリがある、いちばん近いディレクトリを返す。
func ancestorWith(dir, name string) (string, bool) {
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, name)); err == nil {
			return d, true
		}
		if filepath.Dir(d) == d {
			return "", false
		}
	}
}

// moduleDir は、main のパッケージのディレクトリ dir から、main のモジュールのルートを求める。
// パッケージのパスがモジュールのパスの下になければ、dir を返す。
func moduleDir(dir string, info *buildinfo.BuildInfo) string {
	if sub, ok := strings.CutPrefix(info.Path, info.Main.Path); ok && strings.HasPrefix(sub, "/") {
		if trimmed, ok := strings.CutSuffix(dir, filepath.FromSlash(sub)); ok {
			return trimmed
		}
	}
	return dir
}

// localReplaces は、相対パス（./ か ../ で始まる）で replace した依存のモジュールのディレクトリを、
// main のモジュールのルート mod から求めて返す。go.mod の replace の相対パスは、その go.mod のディレクトリからの
// パス（https://go.dev/ref/mod#go-mod-file-replace）。ほかの replace（モジュールのパスや絶対パス）は含めない。
func localReplaces(mod string, deps []*debug.Module) []string {
	var dirs []string
	for _, d := range deps {
		if d.Replace == nil {
			continue
		}
		if p := d.Replace.Path; strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") {
			dirs = append(dirs, filepath.Join(mod, filepath.FromSlash(p)))
		}
	}
	return dirs
}

// commonDir は、base とほかのディレクトリをすべて含む、いちばん近いディレクトリを返す。
func commonDir(base string, dirs ...string) string {
	root := filepath.Clean(base)
	for _, d := range dirs {
		for !within(root, filepath.Clean(d)) {
			root = filepath.Dir(root)
		}
	}
	return root
}

// within は、d が root そのものか、root の下にあるかを返す。
func within(root, d string) bool {
	if root == d || filepath.Dir(root) == root {
		return true
	}
	return strings.HasPrefix(d, root+string(filepath.Separator))
}

// Rel は、デバッグ情報のパス file を、リポジトリからの相対パスにする。シンボリックリンクの下のファイルは、リンクの先のパス
// （staging/src/k8s.io/... など）にする。リポジトリの外（Go のモジュールキャッシュ、GOROOT など）のファイルは、そのまま返す。
func (t Tree) Rel(file string) string {
	if t.root == "" {
		return file
	}
	rel, ok := strings.CutPrefix(file, t.root+string(filepath.Separator))
	if !ok {
		return file
	}
	rel = filepath.ToSlash(rel)
	for _, l := range t.links {
		if rest, ok := strings.CutPrefix(rel, l.from+"/"); ok {
			return l.to + "/" + rest
		}
	}
	return rel
}

// Abs は Rel の逆。リポジトリからの相対パスを、デバッグ情報の絶対パスに戻す。
func (t Tree) Abs(file string) string {
	if t.root == "" || filepath.IsAbs(file) {
		return file
	}
	return filepath.Join(t.root, filepath.FromSlash(t.Built(file)))
}

// Built は、リポジトリからの相対パス file を、デバッグ情報でのルートからの相対パスにする。シンボリックリンクの先のファイルは、
// リンクの側のパス（vendor/k8s.io/... など）にする。
func (t Tree) Built(file string) string {
	for _, l := range t.links {
		if rest, ok := strings.CutPrefix(file, l.to+"/"); ok {
			return l.from + "/" + rest
		}
	}
	return file
}
