package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// 公式ドキュメント（kubernetes/website）の、説明パネルの「使い方」のタブで使う部分
// （docs/decisions/0023-goal-driven-reading.md の「A. 公式ドキュメントの取り方」）。

// KubeVersion は、Kubernetes のバージョンの major と minor（例: 1.36）。docs のブランチ（release-1.36）を決めるのに使う。
type KubeVersion struct {
	Major, Minor int
}

// String は "1.36" の形を返す。
func (v KubeVersion) String() string {
	return fmt.Sprintf("%d.%d", v.Major, v.Minor)
}

// ParseKubeVersion は "1.36" の形のバージョンを読む。前の v、パッチ、うしろの文字（1.36.0、v1.36、1.36+）は受け付けない。
// 形が違えば ErrInvalidArgument を包んで返す。
func ParseKubeVersion(s string) (KubeVersion, error) {
	m := kubeVersionPattern.FindStringSubmatch(s)
	if m == nil {
		return KubeVersion{}, fmt.Errorf("kubernetes version %q is not of the form <major>.<minor>: %w", s, ErrInvalidArgument)
	}
	major, errMajor := strconv.Atoi(m[1])
	minor, errMinor := strconv.Atoi(m[2])
	if errMajor != nil || errMinor != nil {
		return KubeVersion{}, fmt.Errorf("kubernetes version %q is out of range: %w", s, ErrInvalidArgument)
	}
	return KubeVersion{Major: major, Minor: minor}, nil
}

var kubeVersionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})$`)

// Docs は、あるバージョンの docs のページと、ページの中に入れるファイル。置き場所は、DocsFormat.LayoutOf で決まる DocsLayout。
type Docs struct {
	// Version は、求めたバージョン。
	Version KubeVersion
	// Branch は、実際に取り出したブランチ（DocsFormat.BranchesFor のどれか）。
	Branch string
	// Commit は、取り出したコミットのハッシュ（完全な形）。
	Commit string
	// RemoteURL は、ファイルへのリンクに使うリモートのリポジトリの URL（例: https://github.com/kubernetes/website）。
	// 作れなければ空。
	RemoteURL string
	// Pages は、ページのファイル（DocsLayout.IsPage）。パスの順。
	Pages []DocFile
	// Examples は、例のファイル（DocsLayout.IsExample）。パスの順。
	Examples []DocFile
	// Partials は、ほかのページに入れる文と用語のファイル（DocsLayout.IsPartial）。パスの順。
	Partials []DocFile
}

// DocFile は、docs のリポジトリの1つのファイル。
type DocFile struct {
	// Path は、リポジトリからの相対パス（CleanRepoPath を通る形。例: content/en/docs/concepts/workloads/pods/_index.md）。
	Path    string
	Content []byte
}

// IsDocsPagePath は、p が Markdown のファイルを指す、正規化した相対パスかを返す。どのディレクトリに置くかは docs の書き方で
// 変わるので、ここでは確かめない（DocsLayout.IsPage）。
func IsDocsPagePath(p string) bool {
	c, err := CleanRepoPath(p)
	return err == nil && c == p && strings.HasSuffix(p, ".md")
}

func isUnder(p, dir string) bool {
	c, err := CleanRepoPath(p)
	return err == nil && c == p && dir != "" && strings.HasPrefix(p, dir+"/")
}
