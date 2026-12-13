// Package sourcepath は、追跡の実装（Delve、eBPF）が、デバッグ情報のソースの絶対パスとリポジトリからの相対パス
// （domain.Frame.File の決まり）を行き来するための関数を持つ。
package sourcepath

import (
	"debug/buildinfo"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
)

// Root は、main.main のファイルの絶対パスから、デバッグ情報のパスを相対パスに直すときのルートを推し量る。
// ビルドは手元のリポジトリで行うので（docs/experiments/0008 の案B）、デバッグ情報のパスはそのリポジトリの絶対パスになる。
// main.main のディレクトリから上にたどって .git のあるディレクトリをルートにする。etcd のように main のモジュールが
// リポジトリの下のディレクトリにあっても、ほかのモジュール（etcd の api など）のファイルを同じルートから表せる。
// .git が見つからなければ（git archive で取り出したソース、#377）、ビルドの情報から決める。パッケージのパスと
// モジュールのパスの差からモジュールのルートを求め、ほかのモジュールを相対パス（etcd の ../api など）で replace
// していれば、それらを含むいちばん近いディレクトリまで広げる。
// パスが絶対パスでなければ（-trimpath のビルド）、空を返し、パスを直さない。
func Root(mainFile string, info *buildinfo.BuildInfo) string {
	if !filepath.IsAbs(mainFile) {
		return ""
	}
	dir := filepath.Dir(mainFile)
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	if info == nil {
		return dir
	}
	mod := moduleDir(dir, info)
	return commonDir(mod, localReplaces(mod, info.Deps)...)
}

// moduleDir は、main のパッケージのディレクトリ dir から、main のモジュールのルートを求める。
// パッケージのパスがモジュールのパスの下になければ、dir を返す。
func moduleDir(dir string, info *buildinfo.BuildInfo) string {
	if info.Main.Path == "" {
		return dir
	}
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

// Rel は、root の下のファイルを root からの相対パスにする。root の外（Go のモジュールキャッシュ、
// GOROOT など）のファイルは、そのまま返す。
func Rel(root, file string) string {
	if root == "" {
		return file
	}
	if rel, ok := strings.CutPrefix(file, root+string(filepath.Separator)); ok {
		return filepath.ToSlash(rel)
	}
	return file
}

// Abs は Rel の逆。root からの相対パスを、デバッグ情報の絶対パスに戻す。
func Abs(root, file string) string {
	if root == "" || filepath.IsAbs(file) {
		return file
	}
	return filepath.Join(root, filepath.FromSlash(file))
}
