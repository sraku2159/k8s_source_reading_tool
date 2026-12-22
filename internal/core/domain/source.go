package domain

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"syscall"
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

// goVersionFile は、参照先のビルドに使う Go のバージョンを書いたファイルと、その読み方。
type goVersionFile struct {
	// path は、参照先の直下からの相対パス（/ 区切り）。
	path string
	// parse は、中身からバージョンを返す。バージョンが書かれていなければ "" と nil を返す。
	parse func([]byte) (string, error)
}

// goVersionFiles は、Go のバージョンを読むファイルを、読む順に並べた表。最初にバージョンが取れたファイルのバージョンを使う。
// 参照先の書き方が増えたら、ここに1行足す（docs/decisions/0035-version-differences.md）。
var goVersionFiles = []goVersionFile{
	// Kubernetes はバージョンをリポジトリの直下の .go-version に書き、ビルドはそのバージョンを使う
	// （https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L527）。
	{path: ".go-version", parse: parseGoVersionFile},
	// 古い Kubernetes（v1.26.0 など）は .go-version がなく、ビルドに使うイメージのタグにバージョンを書く。go.mod の go の行は、ビルドの最低の
	// Go より古いことがあるので、こちらを先に読む（v1.23.0 は go.mod が 1.16、イメージが 1.17.3、最低が go1.17.0。
	// https://github.com/kubernetes/kubernetes/blob/v1.23.0/hack/lib/golang.sh?plain=1#L483）。
	{path: "build/build-image/cross/VERSION", parse: parseCrossVersion},
	{path: "go.mod", parse: parseGoModVersion},
}

// ReadGoVersion は、参照先のビルドに使う Go のバージョンを返す。read で goVersionFiles のファイルを順に読み、最初にバージョンが
// 取れたファイルのバージョンにする。read は、参照先の直下からの相対パス（/ 区切り）の中身を返す。ないファイルは
// fs.ErrNotExist か syscall.ENOTDIR を包んだ誤り（os.ReadFile の誤りなど）を返せば、飛ばして次のファイルを読む。そのほかの
// 誤りはそのまま返す。
//
// どのファイルからもバージョンが取れないとき、バージョンの形でないときは error を返す。返すバージョンは、mise や GOTOOLCHAIN にそのまま
// 渡せる形になる。
func ReadGoVersion(read func(path string) ([]byte, error)) (string, error) {
	names := make([]string, 0, len(goVersionFiles))
	for _, f := range goVersionFiles {
		names = append(names, f.path)
		b, err := read(f.path)
		// ENOTDIR は、途中のディレクトリの名前のファイルがあること。etcd 3.5 以前は build がファイルなので、
		// build/build-image/cross/VERSION を読むとこの誤りになる（https://github.com/etcd-io/etcd/blob/v3.5.4/build）。
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("read %s: %w", f.path, err)
		}
		v, err := f.parse(b)
		if err != nil {
			return "", fmt.Errorf("%s: %w", f.path, err)
		}
		if v != "" {
			return v, nil
		}
	}
	return "", fmt.Errorf("no Go version in %s", strings.Join(names, " or "))
}

// parseGoVersionFile は、.go-version の中身（バージョンだけを書いた1行）を読む。空なら "" を返す。
func parseGoVersionFile(b []byte) (string, error) {
	v := strings.TrimSpace(string(b))
	if v == "" {
		return "", nil
	}
	if _, err := parseGoVersion(v); err != nil {
		return "", err
	}
	return v, nil
}

// parseCrossVersion は、Kubernetes の build/build-image/cross/VERSION（ビルドに使う kube-cross のイメージのタグ）から
// Go のバージョンを読む。空なら "" を返す。タグの形は2つある。
//   - 新しい形（v1.23.0 など）: "v1.23.0-go1.17.3-bullseye.0"。go の後ろが Go のバージョン。
//   - 古い形（v1.22.0 など）: "v1.16.6-1"、"v1.15.0-rc.1-1"。v の後ろが Go のバージョン。Go 1.20 までの最初のリリースは 1.15.0 でなく 1.15、
//     リリース候補は 1.15rc1 と書くので（https://go.dev/doc/toolchain）、その形に直す。
func parseCrossVersion(b []byte) (string, error) {
	tag := strings.TrimSpace(string(b))
	if tag == "" {
		return "", nil
	}
	v := crossGoVersion(tag)
	if _, err := parseGoVersion(v); err != nil {
		return "", fmt.Errorf("image tag %q: %w", tag, err)
	}
	return v, nil
}

// crossGoVersion は、kube-cross のイメージのタグから Go のバージョンの部分を取り出す。バージョンの形かどうかは確かめない。
func crossGoVersion(tag string) string {
	if _, rest, ok := strings.Cut(tag, "-go"); ok {
		v, _, _ := strings.Cut(rest, "-")
		return v
	}
	v, rest, _ := strings.Cut(strings.TrimPrefix(tag, "v"), "-")
	v = strings.TrimSuffix(v, ".0")
	if rc, ok := strings.CutPrefix(rest, "rc."); ok {
		n, _, _ := strings.Cut(rc, "-")
		v += "rc" + n
	}
	return v
}

// parseGoModVersion は、go.mod の go と toolchain の行を読み、Go の仕様（https://go.dev/doc/toolchain 、
// https://go.dev/ref/mod#go-mod-file-toolchain）に合わせて次のようにバージョンを決める。どちらの行もなければ "" を返す。
//   - 行の末尾の // コメントは無視する。
//   - toolchain の名前 go<V> と go<V>-<suffix> からは、V の部分を取る。toolchain default は、ないものとして go の行に戻す。
//   - go と toolchain の両方があれば、Go のバージョンの順序（CompareGoVersions）で新しいほうを使う。
func parseGoModVersion(goMod []byte) (string, error) {
	var goLine, toolchain string
	for line := range strings.SplitSeq(string(goMod), "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		switch fields[0] {
		case "go":
			goLine = fields[1]
		case "toolchain":
			if fields[1] == "default" {
				toolchain = ""
				continue
			}
			name, ok := strings.CutPrefix(fields[1], "go")
			if !ok {
				return "", fmt.Errorf("invalid toolchain name %q", fields[1])
			}
			toolchain, _, _ = strings.Cut(name, "-")
		}
	}
	var newest string
	for _, v := range []string{goLine, toolchain} {
		if v == "" {
			continue
		}
		if _, err := parseGoVersion(v); err != nil {
			return "", err
		}
		if newest == "" || CompareGoVersions(v, newest) > 0 {
			newest = v
		}
	}
	return newest, nil
}

// goVersion は、版を比べるために分けたもの。kind は、言語の版（1.N）、beta、rc、リリース（1.N.P）の順に大きい。
type goVersion struct {
	major, minor, kind, num int
}

const (
	goLanguage = iota
	goBeta
	goRC
	goRelease
)

// parseGoVersion は、1.N、1.N.P、1.NrcR、1.NbetaR の形の版を分ける。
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

// CompareGoVersions は、Go の版の順序（https://go.dev/doc/toolchain の「Go versions」）で a と b を比べ、
// a が古ければ負、同じなら 0、新しければ正を返す。例: 1.21 < 1.21rc1 < 1.21.0 < 1.21.1、1.20rc1 < 1.20 < 1.20.1。
// どちらかが版の形でなければ、文字列として比べる。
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
	// File はリポジトリからの相対パス。
	File   string
	Line   int
	Column int
}
