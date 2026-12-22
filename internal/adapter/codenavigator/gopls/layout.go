package gopls

import (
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

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 参照先のソースは、書かれた時期によって gopls に読ませる形が違う（docs/decisions/0035-version-differences.md、#805）。
// どの参照先をどの形で読むかは定義（gopls.yaml の readings）にあり、ここには、事実を集める処理と、形ごとの作り方を置く。
//
//   - モジュールモード: 作業ツリーをそのまま開く。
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

// newLayout は、作業ツリー root（シンボリックリンクを解いた絶対パス）の読ませ方を、定義 d で決める。GOPATH モードなら、
// gopathDir の下に作業ツリーごとの GOPATH を作る。作業ツリーには何も書かない。
func newLayout(d Definition, root, gopathDir string) (layout, error) {
	tree := os.DirFS(root)
	p, ok, err := d.planGOPATH(tree)
	if err != nil {
		return layout{}, err
	}
	if !ok {
		return layout{dir: root, mounts: []mount{{at: root}}}, nil
	}
	if gopathDir == "" {
		return layout{}, errors.New("GOPATHDir is empty, but the source has to be read in GOPATH mode")
	}
	links, err := innerLinks(tree, vendorLinks)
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

// layout は、GOPATH を gopath に置いたときの layout を返す。links は vendor/ の中のリンク（innerLinks の答え）。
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

// planGOPATH は、作業ツリー tree を GOPATH モードで読むなら、その形を返す。モジュールモードで読むなら ok を false にする。
func (d Definition) planGOPATH(tree fs.FS) (p gopathPlan, ok bool, err error) {
	r, err := d.reading(tree)
	if err != nil {
		return gopathPlan{}, false, err
	}
	switch r.Mode {
	case ModeModule:
		return gopathPlan{}, false, nil
	case ModeGOPATH:
		importPath := r.ImportPath
		if importPath == "" {
			if importPath, _, err = rootImportPath(tree, d.ImportPaths); err != nil {
				return gopathPlan{}, false, err
			}
		}
		if !validSubpath(importPath) {
			return gopathPlan{}, false, fmt.Errorf("invalid import path %q of the source", importPath)
		}
		return gopathPlan{importPath: importPath, link: "src/" + importPath}, true, nil
	case ModeGOPATHVendor:
		return gopathPlan{importPath: r.ImportPath, link: "src", target: r.VendorDir}, true, nil
	default:
		return gopathPlan{}, false, fmt.Errorf("unknown mode %q", r.Mode)
	}
}

// reading は、作業ツリー tree の読ませ方を、d.Readings の条件で選ぶ。事実は候補と条件の順に集め、条件が
// 1つ外れたら次の候補に移る。先に決まれば、残りの条件のファイルは読まない。読めないファイルは「ない」とみなさず、誤りにする。
func (d Definition) reading(tree fs.FS) (Reading, error) {
	var (
		facts domain.Facts
		sel   domain.Selection[Reading]
	)
	for i, c := range d.Readings {
		for _, w := range c.When {
			v, ok, err := d.Fact(tree, w.Fact)
			switch {
			case err != nil:
				return Reading{}, fmt.Errorf("%s: %w", w.Fact, err)
			case ok:
				facts.Set(w.Fact, v)
			default:
				facts.SetAbsent(w.Fact)
			}
			if !w.Check(facts).Holds {
				break
			}
		}
		if sel = domain.SelectCandidate(d.Readings[:i+1], facts); sel.Chosen != nil {
			return sel.Chosen.Value, nil
		}
	}
	return Reading{}, fmt.Errorf("how to read the source: %s", sel.Reason())
}

// Fact は、読ませ方の候補の条件に書ける事実 key の値を、作業ツリー tree から読む。なければ ok を false にする。
func (d Definition) Fact(tree fs.FS, key domain.FactKey) (value string, ok bool, err error) {
	switch kind, subject := key.Split(); kind {
	case factFile:
		return readFile(tree, subject)
	case factLinks:
		links, err := innerLinks(tree, subject)
		names := make([]string, len(links))
		for i, l := range links {
			names[i] = l.at
		}
		return strings.Join(names, " "), len(links) > 0, err
	case factImportPath:
		return rootImportPath(tree, d.ImportPaths)
	default:
		return "", false, errors.New("unknown fact")
	}
}

// rootImportPath は、作業ツリーの直下の import パスを、lines の最初に見つかった行から返す。どの行もなければ ok を false に
// する。import パスの形は確かめない。
func rootImportPath(tree fs.FS, lines []ImportPathLine) (importPath string, ok bool, err error) {
	for _, l := range lines {
		text, _, err := readFile(tree, l.File)
		if err != nil {
			return "", false, err
		}
		for line := range strings.Lines(text) {
			if v, ok := strings.CutPrefix(line, l.Prefix); ok {
				v, _, _ = strings.Cut(v, "//")
				return strings.Trim(strings.TrimSpace(v), `"`), true, nil
			}
		}
	}
	return "", false, nil
}

// vendorLinks は、vendor/<ホスト>/<名前> に合う glob。GOPATH モードで、staging のファイルを開くパスを決めるのに使う。
const vendorLinks = "vendor/*/*"

// innerLinks は、glob に合うもののうち、作業ツリーの中のディレクトリを指すシンボリックリンクを、リンクの名前の順に返す
// （Kubernetes の vendor/k8s.io/api から staging/src/k8s.io/api など）。at は作業ツリーからの相対パス。
func innerLinks(tree fs.FS, glob string) ([]mount, error) {
	names, err := fs.Glob(tree, glob)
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

// readFile は、tree の name の中身を返す。ディレクトリの中身は空にする。name がなければ ok を false にする。
func readFile(tree fs.FS, name string) (text string, ok bool, err error) {
	info, err := fs.Stat(tree, name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if info.IsDir() {
		return "", true, nil
	}
	b, err := fs.ReadFile(tree, name)
	return string(b), err == nil, err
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
