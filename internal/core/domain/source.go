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

// ParseGoVersion は、参照先のビルドに使う Go の版を返す。Kubernetes は版をリポジトリの直下の .go-version に書き、
// ビルドはその版を使う（https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L527）。
// goVersionFile（.go-version の中身）が空なら、goMod（go.mod の中身）の toolchain、なければ go の行の版を使う。
// どちらからも版が取れないとき、版の形（数字で始まり、数字、英小文字、ドットだけからなる）でないときは error を返す。
func ParseGoVersion(goVersionFile, goMod []byte) (string, error) {
	v := strings.TrimSpace(string(goVersionFile))
	if v == "" {
		var goLine string
		for line := range strings.SplitSeq(string(goMod), "\n") {
			fields := strings.Fields(line)
			if len(fields) != 2 {
				continue
			}
			switch fields[0] {
			case "toolchain":
				v = strings.TrimPrefix(fields[1], "go")
			case "go":
				goLine = fields[1]
			}
		}
		if v == "" {
			v = goLine
		}
	}
	if v == "" {
		return "", fmt.Errorf("no Go version in .go-version or go.mod")
	}
	if v[0] < '0' || v[0] > '9' || strings.IndexFunc(v, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r == '.')
	}) >= 0 {
		return "", fmt.Errorf("invalid Go version %q", v)
	}
	return v, nil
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

// Position はソースコードの中の位置。行と列は1から数える。
type Position struct {
	// File はリポジトリからの相対パス。
	File   string
	Line   int
	Column int
}
