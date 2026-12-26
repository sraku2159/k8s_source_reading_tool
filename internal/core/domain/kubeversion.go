package domain

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// KubeVersionReader は、Kubernetes のバージョンの読み方の名前。読み方の実装は、このファイルの kubeVersionReaders にある。
type KubeVersionReader string

const (
	// KubeVersionFileText は、Path のファイルの中身から、Pattern に最初に当たる文を探す。
	KubeVersionFileText KubeVersionReader = "file-text"
	// KubeVersionFileNames は、Path のディレクトリ（空なら参照先の直下）のファイルの名前のうち、Pattern に当たるものの、
	// いちばん新しいバージョンを使う。
	KubeVersionFileNames KubeVersionReader = "file-names"
)

// KubeVersionRule は、参照先の1つのコミットから Kubernetes のバージョンを読む方法。
type KubeVersionRule struct {
	// Name は、読む場所の名前。エラーの文に出す。
	Name   string
	Reader KubeVersionReader
	// Path は、参照先の直下からの相対パス（/ 区切り）。
	Path string
	// Pattern は、バージョンを "1.36" の形で書いた所の正規表現（RE2）。かっこ1つでバージョンを囲む。
	Pattern *regexp.Regexp
}

// KubeVersionRules は、Kubernetes のバージョンの読み方を、使う順に並べた表。最初にバージョンが取れたものを使う。値は外側から
// 渡す（docs/decisions/0036-dynamic-capabilities.md の「外部注入」、#829）。
type KubeVersionRules []KubeVersionRule

// kubeVersionSource は、参照先の1つのコミットのファイルの読み方（KubeVersionRules.Read の引数）。
type kubeVersionSource struct {
	readFile func(path string) ([]byte, error)
	listDir  func(dir string) ([]DirEntry, error)
}

// kubeVersionReaders は、読み方の名前から実装へ。実装は、バージョンが書かれていなければ ErrNotFound を包んで返す。
var kubeVersionReaders = map[KubeVersionReader]func(KubeVersionRule, kubeVersionSource) (KubeVersion, error){
	KubeVersionFileText:  readKubeVersionText,
	KubeVersionFileNames: readKubeVersionNames,
}

// Validate は、表の形を確かめる。形が違えば ErrInvalidArgument を包んで返す。
func (rules KubeVersionRules) Validate() error {
	if len(rules) == 0 {
		return fmt.Errorf("no rule to read the Kubernetes version: %w", ErrInvalidArgument)
	}
	seen := make(map[string]bool, len(rules))
	for i, r := range rules {
		if err := r.validate(); err != nil {
			return fmt.Errorf("rules[%d] %q: %w", i, r.Name, err)
		}
		if seen[r.Name] {
			return fmt.Errorf("rules[%d]: duplicate name %q: %w", i, r.Name, ErrInvalidArgument)
		}
		seen[r.Name] = true
	}
	return nil
}

func (r KubeVersionRule) validate() error {
	inRoot := r.Reader == KubeVersionFileNames && r.Path == ""
	switch {
	case r.Name == "":
		return fmt.Errorf("no name: %w", ErrInvalidArgument)
	case kubeVersionReaders[r.Reader] == nil:
		known := slices.Sorted(maps.Keys(kubeVersionReaders))
		return fmt.Errorf("unknown reader %q (known: %v): %w", r.Reader, known, ErrInvalidArgument)
	case !inRoot && !isSubpath(r.Path):
		return fmt.Errorf("path %q is not inside the source: %w", r.Path, ErrInvalidArgument)
	case r.Pattern == nil || r.Pattern.NumSubexp() != 1:
		return fmt.Errorf("pattern needs exactly one group around the version: %w", ErrInvalidArgument)
	}
	return nil
}

// Read は、参照先の Kubernetes のバージョンの major と minor を返す。rules の順に試し、最初に取れたバージョンにする。readFile は
// 参照先の直下からの相対パスのファイルの中身を、listDir はディレクトリ（空なら直下）の中身を返す。ないファイルとディレクトリに
// ErrNotFound を包んだエラーを返せば、飛ばして次の読み方を試す。そのほかのエラーはそのまま返す。どの読み方でも取れなければ
// （Kubernetes でない参照先など）ErrNotFound を包んで返す。rules は Validate を通っている前提。
func (rules KubeVersionRules) Read(readFile func(path string) ([]byte, error), listDir func(dir string) ([]DirEntry, error)) (KubeVersion, error) {
	src := kubeVersionSource{readFile: readFile, listDir: listDir}
	names := make([]string, 0, len(rules))
	for _, r := range rules {
		v, err := kubeVersionReaders[r.Reader](r, src)
		if err == nil {
			return v, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return KubeVersion{}, fmt.Errorf("read %s: %w", r.Name, err)
		}
		names = append(names, r.Name)
	}
	return KubeVersion{}, fmt.Errorf("no Kubernetes version in %s: %w", strings.Join(names, ", "), ErrNotFound)
}

// readKubeVersionText は KubeVersionFileText の実装。当たる文がないときと、値が "1.36" の形でないときは ErrNotFound を
// 包んで返す。
func readKubeVersionText(r KubeVersionRule, src kubeVersionSource) (KubeVersion, error) {
	b, err := src.readFile(r.Path)
	if err != nil {
		return KubeVersion{}, err
	}
	m := r.Pattern.FindSubmatch(b)
	if m == nil {
		return KubeVersion{}, fmt.Errorf("%s has no text matching %s: %w", r.Path, r.Pattern, ErrNotFound)
	}
	v, err := ParseKubeVersion(string(m[1]))
	if err != nil {
		return KubeVersion{}, fmt.Errorf("%s: version %q: %w", r.Path, m[1], ErrNotFound)
	}
	return v, nil
}

// readKubeVersionNames は KubeVersionFileNames の実装。
func readKubeVersionNames(r KubeVersionRule, src kubeVersionSource) (KubeVersion, error) {
	entries, err := src.listDir(r.Path)
	if err != nil {
		return KubeVersion{}, err
	}
	var newest KubeVersion
	for _, e := range entries {
		m := r.Pattern.FindStringSubmatch(e.Name)
		if m == nil || e.Dir {
			continue
		}
		if v, err := ParseKubeVersion(m[1]); err == nil && newest.before(v) {
			newest = v
		}
	}
	if newest == (KubeVersion{}) {
		return KubeVersion{}, fmt.Errorf("directory %q has no file name matching %s: %w", r.Path, r.Pattern, ErrNotFound)
	}
	return newest, nil
}

// before は、v が w より古いことを返す。
func (v KubeVersion) before(w KubeVersion) bool {
	return v.Major < w.Major || v.Major == w.Major && v.Minor < w.Minor
}

// releaseTag は、Kubernetes のリリースのタグの形（v1.36.0、v1.36.0-rc.1）。
var releaseTag = regexp.MustCompile(`^v([0-9]+\.[0-9]+)\.[0-9]+(-(alpha|beta|rc)\.[0-9]+)?$`)

// KubeVersionOfTag は、参照先の指定 ref がリリースのタグの形なら、そのバージョンを返す。ソースを取り出す前にバージョンを知る
// ために使う。
func KubeVersionOfTag(ref string) (KubeVersion, bool) {
	m := releaseTag.FindStringSubmatch(ref)
	if m == nil {
		return KubeVersion{}, false
	}
	v, err := ParseKubeVersion(m[1])
	return v, err == nil
}
