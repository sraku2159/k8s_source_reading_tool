package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// 公式ドキュメント（kubernetes/website）の、説明パネルの「使い方」のタブで使う部分
// （docs/decisions/0023-goal-driven-reading.md の「A. 公式ドキュメントの取り方」）。

// DocsPagesDir は、kubernetes/website の英語の docs のページを置くディレクトリ（リポジトリからの相対パス）。
const DocsPagesDir = "content/en/docs"

// DocsExamplesDir は、docs のページがショートコード code_sample で中に入れる例のファイルを置くディレクトリ。
const DocsExamplesDir = "content/en/examples"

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

// KubeBinaryVersionFile は、Kubernetes のソースで、ビルドしたバージョンの major と minor を書いたファイル。
const KubeBinaryVersionFile = "staging/src/k8s.io/component-base/version/base.go"

// ParseKubeBinaryVersion は、KubeBinaryVersionFile の中身から DefaultKubeBinaryVersion（例: "1.36"）を読む。
// Kubernetes は 1.31 からこの定数を持つ（https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/version/base.go#L60-L63）。
// 定数がないとき、値が "1.36" の形でないときは ErrNotFound を包んで返す。
func ParseKubeBinaryVersion(baseGo []byte) (KubeVersion, error) {
	m := kubeBinaryVersionPattern.FindSubmatch(baseGo)
	if m == nil {
		return KubeVersion{}, fmt.Errorf("%s has no DefaultKubeBinaryVersion: %w", KubeBinaryVersionFile, ErrNotFound)
	}
	v, err := ParseKubeVersion(string(m[1]))
	if err != nil {
		return KubeVersion{}, fmt.Errorf("%s: DefaultKubeBinaryVersion %q: %w", KubeBinaryVersionFile, m[1], ErrNotFound)
	}
	return v, nil
}

var kubeBinaryVersionPattern = regexp.MustCompile(`(?m)^\s*DefaultKubeBinaryVersion\s*=\s*"([^"]*)"`)

// DocsBranches は、バージョン v の docs を探すブランチを、使う順に返す。リリースのブランチ（release-1.36）、リリース前の
// ブランチ（dev-1.37）、最新（main）の順。
func DocsBranches(v KubeVersion) []string {
	return []string{"release-" + v.String(), "dev-" + v.String(), "main"}
}

// Docs は、あるバージョンの docs のページと例のファイル。
type Docs struct {
	// Version は、求めたバージョン。
	Version KubeVersion
	// Branch は、実際に取り出したブランチ（DocsBranches のどれか）。
	Branch string
	// Commit は、取り出したコミットのハッシュ（完全な形）。
	Commit string
	// RemoteURL は、ファイルへのリンクに使うリモートのリポジトリの URL（例: https://github.com/kubernetes/website）。
	// 作れなければ空。
	RemoteURL string
	// Pages は、DocsPagesDir の下の Markdown（.md）のファイル。パスの順。
	Pages []DocFile
	// Examples は、DocsExamplesDir の下のファイル。パスの順。
	Examples []DocFile
}

// DocFile は、docs のリポジトリの1つのファイル。
type DocFile struct {
	// Path は、リポジトリからの相対パス（CleanRepoPath を通る形。例: content/en/docs/concepts/workloads/pods/_index.md）。
	Path    string
	Content []byte
}

// IsDocsPagePath は、p が DocsPagesDir の下の Markdown のファイルを指す、正規化した相対パスかを返す。
func IsDocsPagePath(p string) bool {
	return isUnder(p, DocsPagesDir) && strings.HasSuffix(p, ".md")
}

// IsDocsExamplePath は、p が DocsExamplesDir の下のファイルを指す、正規化した相対パスかを返す。
func IsDocsExamplePath(p string) bool {
	return isUnder(p, DocsExamplesDir)
}

func isUnder(p, dir string) bool {
	c, err := CleanRepoPath(p)
	return err == nil && c == p && strings.HasPrefix(p, dir+"/")
}
