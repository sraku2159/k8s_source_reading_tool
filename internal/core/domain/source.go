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
	// Ref はブランチ、タグ、コミットのどれか。
	Ref string
}

// ResolvedSource は、参照先をコミットまで解決したもの。
type ResolvedSource struct {
	Spec SourceSpec
	// Commit はコミットのハッシュ（完全な形）。
	Commit string
	// RemoteURL は permalink に使うリモートのリポジトリの URL。
	RemoteURL string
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
