package domain

import (
	"fmt"
	"path"
	"strings"
	"time"
)

// SourceSpec は参照先の指定。設定で渡す。
type SourceSpec struct {
	// Location はローカルのリポジトリのパスか、リモートのリポジトリの URL。
	Location string
	// Ref はブランチ、タグ、コミットのどれか。WorkingTree のときは使わない。
	Ref string
	// WorkingTree が true なら、Location の手元のリポジトリの作業ツリーを、コミットしていない変更も含めて
	// そのまま使う（要件の「手元のソースコードを書き換えたときも、同じようにビルドし直して動かせます」）。
	// Location はバックエンドが動くマシンから読めるパスにする。
	WorkingTree bool
}

// ResolvedSource は、参照先をコミットまで解決したもの。
type ResolvedSource struct {
	Spec SourceSpec
	// Commit はコミットのハッシュ（完全な形）。作業ツリーのときは、その HEAD のコミット。
	Commit string
	// RemoteURL は permalink に使うリモートのリポジトリの URL。
	RemoteURL string
	// WorkTree は、作業ツリーを使うとき（Spec.WorkingTree）の、作業ツリーの絶対パス。それ以外は空。
	// 空でなければ、ファイルは取り出さずにこのディレクトリをそのままビルドに使う。
	WorkTree string
	// Dirty は、解決した時点で作業ツリーにコミットしていない変更（追跡していないファイルを含む）が
	// あったかどうか。true のとき、ビルドしたソースコードの行番号は Commit の permalink とずれうる。
	Dirty bool
}

// goVersion は、バージョンを比べるために分けたもの。kind は、言語のバージョン（1.N）、beta、rc、リリース（1.N.P）の順に大きい。
type goVersion struct {
	major, minor, kind, num int
}

const (
	goLanguage = iota
	goBeta
	goRC
	goRelease
)

// parseGoVersion は、1.N、1.N.P、1.NrcR、1.NbetaR の形のバージョンを分ける。
// Go 1.21 より前は、最初のリリースが 1.N なので、1.N を 1.N.0 と同じリリースとして扱う（https://go.dev/doc/toolchain）。
func parseGoVersion(v string) (goVersion, error) {
	invalid := fmt.Errorf("invalid Go version %q", v)
	number := func(s string) (int, bool) {
		if s == "" || strings.TrimLeft(s, "0123456789") != "" || len(s) > 9 {
			return 0, false
		}
		n := 0
		for _, r := range s {
			n = n*10 + int(r-'0')
		}
		return n, true
	}
	majorText, rest, ok := strings.Cut(v, ".")
	major, okMajor := number(majorText)
	if !ok || !okMajor {
		return goVersion{}, invalid
	}
	end := strings.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' })
	if end < 0 {
		end = len(rest)
	}
	minor, okMinor := number(rest[:end])
	if !okMinor {
		return goVersion{}, invalid
	}
	gv := goVersion{major: major, minor: minor}
	suffix := rest[end:]
	var numText string
	switch {
	case suffix == "":
		gv.kind = goLanguage
		if major == 1 && minor < 21 {
			gv.kind = goRelease
		}
		return gv, nil
	case strings.HasPrefix(suffix, "."):
		gv.kind, numText = goRelease, suffix[1:]
	case strings.HasPrefix(suffix, "rc"):
		gv.kind, numText = goRC, suffix[2:]
	case strings.HasPrefix(suffix, "beta"):
		gv.kind, numText = goBeta, suffix[4:]
	default:
		return goVersion{}, invalid
	}
	if gv.num, ok = number(numText); !ok {
		return goVersion{}, invalid
	}
	return gv, nil
}

// CompareGoVersions は、Go のバージョンの順序（https://go.dev/doc/toolchain の「Go versions」）で a と b を比べ、
// a が古ければ負、同じなら 0、新しければ正を返す。例: 1.21 < 1.21rc1 < 1.21.0 < 1.21.1、1.20rc1 < 1.20 < 1.20.1。
// どちらかがバージョンの形でなければ、文字列として比べる。
func CompareGoVersions(a, b string) int {
	va, errA := parseGoVersion(a)
	vb, errB := parseGoVersion(b)
	if errA != nil || errB != nil {
		return strings.Compare(a, b)
	}
	for _, d := range []int{va.major - vb.major, va.minor - vb.minor, va.kind - vb.kind, va.num - vb.num} {
		if d != 0 {
			return d
		}
	}
	return 0
}

// Commit はコミットの要約。
type Commit struct {
	Hash    string
	Subject string
	Author  string
	Time    time.Time
}

// CleanRepoPath は、リポジトリの中のファイルを指す相対パスを正規化する。
// 空のパス、絶対パス、リポジトリの外を指すパスは ErrInvalidPath を返す。
// 実装は、利用者から受け取ったパスでファイルを読む前にこれを通す。
func CleanRepoPath(p string) (string, error) {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, p)
	}
	c := path.Clean(p)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, p)
	}
	return c, nil
}

// CleanRepoDir は、リポジトリの中のディレクトリを指す相対パスを正規化する。空のパスと、正規化すると "." になるパス
// （"./"、"a/.." など）はリポジトリの直下を表し、空を返す。それ以外は CleanRepoPath と同じく、絶対パスと
// リポジトリの外を指すパスに ErrInvalidPath を返す。
func CleanRepoDir(p string) (string, error) {
	if p == "" || (path.Clean(p) == "." && !strings.ContainsAny(p, "\\\x00")) {
		return "", nil
	}
	return CleanRepoPath(p)
}

// DirEntry は、参照先のディレクトリの中の1つの項目（ファイルかディレクトリ）。
type DirEntry struct {
	// Name は、ディレクトリの中での名前（/ を含まない）。
	Name string
	// Dir は、項目がディレクトリであること。
	Dir bool
}

// Position はソースコードの中の位置。行と列は1から数える。
type Position struct {
	// File はリポジトリからの相対パス。リポジトリの外のファイル（LibraryFile）では、LibraryFile.File の絶対パス。
	File   string
	Line   int
	Column int
}
