package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// kubeVersionRule は、参照先の1つのコミットから Kubernetes のバージョンを読む方法。
type kubeVersionRule struct {
	// name は、読む場所。誤りの文に出す。
	name string
	// read は、readFile と listDir（ReadKubeVersion の引数）でバージョンを読む。書かれていなければ ErrNotFound を包んで返す。
	read func(readFile func(string) ([]byte, error), listDir func(string) ([]DirEntry, error)) (KubeVersion, error)
}

// kubeVersionRules は、Kubernetes のバージョンの読み方を、使う順に並べた表。最初にバージョンが取れたものを使う。
// 参照先の書き方が増えたら、ここに1行足す（docs/decisions/0035-version-differences.md）。
var kubeVersionRules = []kubeVersionRule{
	// Kubernetes は 1.31 から DefaultKubeBinaryVersion を持つ
	// （https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/version/base.go#L60-L63）。
	{name: "DefaultKubeBinaryVersion", read: readKubeBinaryVersion},
	// v1.30 以前は、ソースの中でバージョンの番号を持つファイルが決まっていない（gitVersion はビルドのときに入れる）ので、
	// リリースごとに足される変更履歴のファイルの名前を使う
	// （https://github.com/kubernetes/kubernetes/tree/v1.30.0/CHANGELOG の CHANGELOG-1.30.md）。
	// リリースのブランチとタグではそのバージョンになる。リリースの直後の master では、1つ前のバージョンになる。
	{name: "CHANGELOG/CHANGELOG-1.<minor>.md", read: changelogVersionIn("CHANGELOG")},
	// v1.17.0 などの古いタグは、変更履歴をリポジトリの直下に置く
	// （https://github.com/kubernetes/kubernetes/blob/v1.17.0/CHANGELOG-1.17.md）。
	{name: "CHANGELOG-1.<minor>.md", read: changelogVersionIn("")},
}

// ReadKubeVersion は、参照先の Kubernetes のバージョンの major と minor を返す。kubeVersionRules の順に試し、最初に取れた
// バージョンにする。readFile は参照先の直下からの相対パスのファイルの中身を、listDir はディレクトリ（空なら直下）の中身を
// 返す。ないファイルとディレクトリに ErrNotFound を包んだ誤りを返せば、飛ばして次の読み方を試す。そのほかの誤りは
// そのまま返す。どの読み方でも取れなければ（Kubernetes でない参照先など）ErrNotFound を包んで返す。
func ReadKubeVersion(readFile func(path string) ([]byte, error), listDir func(dir string) ([]DirEntry, error)) (KubeVersion, error) {
	names := make([]string, 0, len(kubeVersionRules))
	for _, r := range kubeVersionRules {
		v, err := r.read(readFile, listDir)
		if err == nil {
			return v, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return KubeVersion{}, fmt.Errorf("read %s: %w", r.name, err)
		}
		names = append(names, r.name)
	}
	return KubeVersion{}, fmt.Errorf("no Kubernetes version in %s: %w", strings.Join(names, ", "), ErrNotFound)
}

// kubeBinaryVersionFile は、Kubernetes のソースで DefaultKubeBinaryVersion を書いたファイル。
const kubeBinaryVersionFile = "staging/src/k8s.io/component-base/version/base.go"

var kubeBinaryVersionPattern = regexp.MustCompile(`(?m)^\s*DefaultKubeBinaryVersion\s*=\s*"([^"]*)"`)

// readKubeBinaryVersion は、kubeBinaryVersionFile の DefaultKubeBinaryVersion（例: "1.36"）を読む。定数がないとき、値が
// "1.36" の形でないときは ErrNotFound を包んで返す。
func readKubeBinaryVersion(readFile func(string) ([]byte, error), _ func(string) ([]DirEntry, error)) (KubeVersion, error) {
	b, err := readFile(kubeBinaryVersionFile)
	if err != nil {
		return KubeVersion{}, err
	}
	m := kubeBinaryVersionPattern.FindSubmatch(b)
	if m == nil {
		return KubeVersion{}, fmt.Errorf("%s has no DefaultKubeBinaryVersion: %w", kubeBinaryVersionFile, ErrNotFound)
	}
	v, err := ParseKubeVersion(string(m[1]))
	if err != nil {
		return KubeVersion{}, fmt.Errorf("%s: DefaultKubeBinaryVersion %q: %w", kubeBinaryVersionFile, m[1], ErrNotFound)
	}
	return v, nil
}

// changelogPattern は、Kubernetes の1つの minor の変更履歴のファイルの名前。etcd も CHANGELOG-3.6.md の形のファイルを持つので
// （https://github.com/etcd-io/etcd/tree/v3.6.8/CHANGELOG）、major は 1 だけにする。
var changelogPattern = regexp.MustCompile(`^CHANGELOG-(1\.[0-9]+)\.md$`)

// changelogVersionIn は、ディレクトリ dir にある変更履歴のファイルの名前のうち、いちばん新しいバージョンを読む関数を返す。
func changelogVersionIn(dir string) func(func(string) ([]byte, error), func(string) ([]DirEntry, error)) (KubeVersion, error) {
	return func(_ func(string) ([]byte, error), listDir func(string) ([]DirEntry, error)) (KubeVersion, error) {
		entries, err := listDir(dir)
		if err != nil {
			return KubeVersion{}, err
		}
		var newest KubeVersion
		for _, e := range entries {
			m := changelogPattern.FindStringSubmatch(e.Name)
			if m == nil || e.Dir {
				continue
			}
			if v, err := ParseKubeVersion(m[1]); err == nil && v.Minor >= newest.Minor {
				newest = v
			}
		}
		if newest == (KubeVersion{}) {
			return KubeVersion{}, fmt.Errorf("directory %q has no CHANGELOG-1.<minor>.md: %w", dir, ErrNotFound)
		}
		return newest, nil
	}
}
