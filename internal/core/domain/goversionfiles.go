package domain

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

// GoVersionFormat は、Go のバージョンを書いたファイルの読み方の名前。読み方の実装は、このファイルの goVersionParsers にある。
type GoVersionFormat string

const (
	// GoVersionPlain は、バージョンだけを書いたファイル（Kubernetes の .go-version）。
	GoVersionPlain GoVersionFormat = "plain"
	// GoVersionCrossImageTag は、kube-cross のイメージのタグを書いたファイル（Kubernetes の build/build-image/cross/VERSION）。
	GoVersionCrossImageTag GoVersionFormat = "cross-image-tag"
	// GoVersionGoMod は、go.mod の go と toolchain の行。
	GoVersionGoMod GoVersionFormat = "gomod"
	// GoVersionMakefile は、Makefile の変数 GO_VERSION のデフォルト（etcd）。
	GoVersionMakefile GoVersionFormat = "makefile"
	// GoVersionTravis は、.travis.yml の go の項目（古い etcd）。
	GoVersionTravis GoVersionFormat = "travis"
)

// goVersionParsers は、読み方の名前から、ファイルの中身からバージョンを返す関数へ。関数は、バージョンが書かれていなければ
// "" と nil を返す。
var goVersionParsers = map[GoVersionFormat]func([]byte) (string, error){
	GoVersionPlain:         parseGoVersionFile,
	GoVersionCrossImageTag: parseCrossVersion,
	GoVersionGoMod:         parseGoModVersion,
	GoVersionMakefile:      parseMakefileVersion,
	GoVersionTravis:        parseTravisVersion,
}

// GoVersionFile は、参照先のビルドに使う Go のバージョンを書いたファイルと、その読み方。
type GoVersionFile struct {
	// Path は、参照先の直下からの相対パス（/ 区切り）。
	Path   string
	Format GoVersionFormat
}

// GoVersionRules は、参照先のビルドに使う Go のバージョンの決め方。値は外側から渡す
// （docs/decisions/0036-dynamic-capabilities.md の「外部注入」、#829）。
type GoVersionRules struct {
	// Files は、ソースに書かれたバージョンの読み方。
	Files GoVersionFiles
	// Replacements は、書かれたバージョンの代わりに別のバージョンを使う決まり（#906）。書いた順に見て、最初に当たるものを使う。
	// どれにも当たらなければ、書かれたバージョンをそのまま使う。
	Replacements []GoReplacement
}

// GoReplacement は、ソースに書かれた Go の代わりに、別の Go を使う決まり。
type GoReplacement struct {
	// Before より古いバージョンが書かれていれば、Use に置き換える（CompareGoVersions）。
	Before string
	// Use は、代わりに使う Go のバージョン。Before 以上にする。
	Use string
	// Reason は、置き換える理由。画面にそのまま出す。
	Reason string
}

// GoChoice は、参照先のビルドに使う Go のバージョンと、その決め手。
type GoChoice struct {
	// Version は、使うバージョン。mise や GOTOOLCHAIN にそのまま渡せる形。
	Version string
	// Declared は、ソースに書かれたバージョン。置き換えていなければ Version と同じ。
	Declared string
	// Reason は、置き換えた理由（GoReplacement.Reason）。置き換えていなければ空。
	Reason string
}

// Replaced は、ソースに書かれたバージョンと違う Go を使うことを返す。
func (c GoChoice) Replaced() bool { return c.Version != c.Declared }

// Validate は、決め方の形を確かめる。形が違えば ErrInvalidArgument を包んで返す。
func (r GoVersionRules) Validate() error {
	if err := r.Files.Validate(); err != nil {
		return err
	}
	for i, rep := range r.Replacements {
		if err := rep.validate(); err != nil {
			return fmt.Errorf("replacements[%d]: %w", i, err)
		}
	}
	return nil
}

func (r GoReplacement) validate() error {
	for name, v := range map[string]string{"before": r.Before, "use": r.Use} {
		if _, err := parseGoVersion(v); err != nil {
			return fmt.Errorf("%s: %w: %w", name, err, ErrInvalidArgument)
		}
	}
	switch {
	case CompareGoVersions(r.Use, r.Before) < 0:
		return fmt.Errorf("use %s is older than before %s: %w", r.Use, r.Before, ErrInvalidArgument)
	case strings.TrimSpace(r.Reason) == "":
		return fmt.Errorf("no reason to use Go %s instead of versions before %s: %w", r.Use, r.Before, ErrInvalidArgument)
	}
	return nil
}

// Read は、参照先のビルドに使う Go のバージョンを決める。ソースに書かれたバージョンを Files で読み（read と返すエラーは
// GoVersionFiles.Read と同じ）、Replacements に当たれば置き換える。r は Validate を通っている前提。
func (r GoVersionRules) Read(read func(path string) ([]byte, error)) (GoChoice, error) {
	declared, err := r.Files.Read(read)
	if err != nil {
		return GoChoice{}, err
	}
	for _, rep := range r.Replacements {
		if CompareGoVersions(declared, rep.Before) < 0 {
			return GoChoice{Version: rep.Use, Declared: declared, Reason: rep.Reason}, nil
		}
	}
	return GoChoice{Version: declared, Declared: declared}, nil
}

// GoVersionFiles は、Go のバージョンを読むファイルを、読む順に並べた表。値は外側から渡す
// （docs/decisions/0036-dynamic-capabilities.md の「外部注入」、#829）。
type GoVersionFiles []GoVersionFile

// Validate は、表の形を確かめる。形が違えば ErrInvalidArgument を包んで返す。
func (files GoVersionFiles) Validate() error {
	if len(files) == 0 {
		return fmt.Errorf("no file to read the Go version from: %w", ErrInvalidArgument)
	}
	seen := make(map[string]bool, len(files))
	for i, f := range files {
		if !isSubpath(f.Path) {
			return fmt.Errorf("files[%d]: path %q is not a file inside the source: %w", i, f.Path, ErrInvalidArgument)
		}
		if goVersionParsers[f.Format] == nil {
			known := slices.Sorted(maps.Keys(goVersionParsers))
			return fmt.Errorf("files[%d] %s: unknown format %q (known: %v): %w", i, f.Path, f.Format, known, ErrInvalidArgument)
		}
		if seen[f.Path] {
			return fmt.Errorf("files[%d]: duplicate path %q: %w", i, f.Path, ErrInvalidArgument)
		}
		seen[f.Path] = true
	}
	return nil
}

// Read は、参照先のソースに書かれた Go のバージョンを返す。read で files のファイルを順に読み、最初にバージョンが取れたファイルの
// バージョンにする。read は、参照先の直下からの相対パス（/ 区切り）の中身を返す。ないファイルに fs.ErrNotExist か
// syscall.ENOTDIR（os.ReadFile のエラーなど）、ErrNotFound（port.SourceBrowser のエラー）を包んだエラーを返せば、飛ばして次の
// ファイルを読む。そのほかのエラーはそのまま返す。
//
// どのファイルからもバージョンが取れないとき、バージョンの形でないときは error を返す。返すバージョンは、mise や GOTOOLCHAIN にそのまま
// 渡せる形になる。files は Validate を通っている前提。
func (files GoVersionFiles) Read(read func(path string) ([]byte, error)) (string, error) {
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, f.Path)
		b, err := read(f.Path)
		// ENOTDIR は、途中のディレクトリの名前のファイルがあること。etcd 3.5 以前は build がファイルなので、
		// build/build-image/cross/VERSION を読むとこのエラーになる（https://github.com/etcd-io/etcd/blob/v3.5.4/build）。
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("read %s: %w", f.Path, err)
		}
		v, err := goVersionParsers[f.Format](b)
		if err != nil {
			return "", fmt.Errorf("%s: %w", f.Path, err)
		}
		if v != "" {
			return v, nil
		}
	}
	return "", fmt.Errorf("no Go version in %s", strings.Join(names, " or "))
}

// isSubpath は、p が参照先の直下より下を指す、/ 区切りの相対パス（.. を含まない）であることを返す。
func isSubpath(p string) bool { return fs.ValidPath(p) && p != "." }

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

// makefileGoVersion は、Makefile の変数 GO_VERSION に値を入れる行。行の頭が # のもの（コメント）には合わない。
var makefileGoVersion = regexp.MustCompile(`(?m)^GO_VERSION[ \t]*[?:]?=[ \t]*([^\s#]*)`)

// parseMakefileVersion は、Makefile の変数 GO_VERSION の値を読む（例: `GO_VERSION ?= 1.12.9`）。変数がないとき、値が空のときと、値が
// ほかの変数やコマンドの結果（$ で始まる）のときは "" を返す。
func parseMakefileVersion(b []byte) (string, error) {
	m := makefileGoVersion.FindSubmatch(b)
	if m == nil || len(m[1]) == 0 || m[1][0] == '$' {
		return "", nil
	}
	v := string(m[1])
	if _, err := parseGoVersion(v); err != nil {
		return "", err
	}
	return v, nil
}

// travisGoLine は、.travis.yml の直下の go の項目の行。値を同じ行に書いていれば、かっこの中に入る。
var travisGoLine = regexp.MustCompile(`^go:[ \t]*(.*)$`)

// parseTravisVersion は、.travis.yml の直下の go の項目から、最初に書かれた Go のバージョンを読む。値は、1つ（go: 1.8.7）、
// 同じ行のリスト（go: [1.8.7, tip]）、次の行からのリスト（- "1.8.7"）のどれでもよい。バージョンの形でない値（tip、1.8.x など）は
// 飛ばす。go の項目がないとき、バージョンの形の値がないときは "" を返す。
func parseTravisVersion(b []byte) (string, error) {
	for _, v := range travisGoValues(string(b)) {
		if _, err := parseGoVersion(v); err == nil {
			return v, nil
		}
	}
	return "", nil
}

// travisGoValues は、.travis.yml の直下の go の項目の値を、書いた順に返す。
func travisGoValues(text string) []string {
	var values []string
	inGo := false
	for line := range strings.Lines(text) {
		line, _, _ = strings.Cut(strings.TrimRight(line, "\r\n"), "#")
		if strings.TrimSpace(line) == "" {
			continue
		}
		item, isItem := strings.CutPrefix(strings.TrimSpace(line), "-")
		switch m := travisGoLine.FindStringSubmatch(line); {
		case m != nil:
			inGo = true
			for v := range strings.SplitSeq(strings.Trim(m[1], "[] \t"), ",") {
				values = append(values, yamlScalar(v))
			}
		case inGo && isItem:
			values = append(values, yamlScalar(item))
		default:
			inGo = false
		}
	}
	return values
}

// yamlScalar は、YAML の1行の値から、前後の空白と引用符を外す。
func yamlScalar(v string) string { return strings.Trim(strings.TrimSpace(v), `"'`) }
