// Package definitions は、外から渡す定義の置き場（kaidoku-dev up --definitions のディレクトリ）を読み、種類ごとに
// 同梱の定義へ重ねる（docs/decisions/0036-dynamic-capabilities.md の「外部注入」、#828）。
//
// 置き場には、種類の名前のディレクトリを置き、その直下に定義のファイル（.yaml、.yml、.json）を置く。
//
//	<置き場>/sources/kubernetes.yaml
//	<置き場>/components/kube-apiserver.yaml
//
// ファイルを読むのは Read だけで、重ねる処理（Kind.Overlay）は、読んだもの（Set）だけで結果が決まる。そのため、使う定義と、
// 画面に出す報告（Kind.Report）が、同じ中身から決まる。
package definitions

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	// maxFileSize と maxFiles は、1つのファイルの大きさと、種類ごとのファイルの数の上限。同梱の定義でいちばん大きい
	// probes.yaml（数十 KB）に対して十分に大きい。
	maxFileSize = 1 << 20
	maxFiles    = 100
)

// File は、読んだ定義のファイル。
type File struct {
	// Path は、置き場からの相対パス（例: sources/kubernetes.yaml）。
	Path string
	// SHA256 は、中身のハッシュ（16進）。
	SHA256 string
	data   []byte
}

// Set は、置き場をある時点で読んだ中身。作ったあとは変わらない。ゼロ値は、外の定義を渡していないこと。
type Set struct {
	dir   string
	files map[domain.DefinitionKind][]File
	// errs は、種類ごとの、読めなかったファイル。
	errs map[domain.DefinitionKind][]domain.DefinitionError
	// whole は、置き場ごと読めなかった誤り。どの種類の外の定義も使わない。
	whole []domain.DefinitionError
	// stray は、どの種類のものでもないファイル。
	stray []domain.DefinitionError
}

// Dir は、読んだ置き場。外の定義を渡していなければ空。
func (s Set) Dir() string { return s.dir }

// Read は、置き場 dir を読む。dir が空なら、外の定義のない Set を返す。読めないもの（置き場の外を指しうるシンボリック
// リンク、大きすぎるファイルなど）は、誤りとして Set に残す。クラスタの起動を止めないので、error は返さない。
// 名前が「.」で始まるものと、拡張子が定義のものでないファイル（README.md など）は読まない。
func Read(dir string) Set {
	if dir == "" {
		return Set{}
	}
	s := Set{dir: dir, files: map[domain.DefinitionKind][]File{}, errs: map[domain.DefinitionKind][]domain.DefinitionError{}}
	// os.Root は、置き場の外へ出るパスを開かない。確かめてから開くまでにファイルが入れ替わっても、外は読まない。
	root, err := os.OpenRoot(dir)
	if err != nil {
		s.whole = []domain.DefinitionError{{Reason: err.Error()}}
		return s
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		s.whole = []domain.DefinitionError{{Reason: err.Error()}}
		return s
	}
	for _, e := range entries {
		name := e.Name()
		kind := domain.DefinitionKind(name)
		switch {
		case strings.HasPrefix(name, "."):
		case e.IsDir():
			s.files[kind], s.errs[kind] = readKind(root, kind)
		case e.Type()&fs.ModeSymlink != 0:
			s.errs[kind] = []domain.DefinitionError{{Kind: kind, File: name, Reason: reasonSymlink}}
		case isDefinitionFile(name):
			s.stray = append(s.stray, domain.DefinitionError{File: name, Reason: "put the file in the directory of its kind, such as sources/" + name})
		}
	}
	return s
}

const reasonSymlink = "symbolic links are not followed; put the file itself in the definitions directory"

// readKind は、種類 kind のディレクトリの直下のファイルを、名前の順に読む。
func readKind(root *os.Root, kind domain.DefinitionKind) ([]File, []domain.DefinitionError) {
	dir := string(kind)
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return nil, []domain.DefinitionError{{Kind: kind, File: dir, Reason: err.Error()}}
	}
	var files []File
	var errs []domain.DefinitionError
	for _, e := range entries {
		p := path.Join(dir, e.Name())
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if e.IsDir() {
			errs = append(errs, domain.DefinitionError{Kind: kind, File: p, Reason: "directories in " + dir + " are not read; put the files directly in " + dir})
			continue
		}
		if !isDefinitionFile(e.Name()) {
			continue
		}
		if len(files) == maxFiles {
			errs = append(errs, domain.DefinitionError{Kind: kind, File: p, Reason: fmt.Sprintf("more than %d files", maxFiles)})
			break
		}
		b, err := readFile(root, p, e.Type())
		if err != nil {
			errs = append(errs, domain.DefinitionError{Kind: kind, File: p, Reason: err.Error()})
			continue
		}
		sum := sha256.Sum256(b)
		files = append(files, File{Path: p, SHA256: hex.EncodeToString(sum[:]), data: b})
	}
	return files, errs
}

// readFile は、通常のファイル p の中身を読む。typ は、ディレクトリの一覧での種類。
func readFile(root *os.Root, p string, typ fs.FileMode) ([]byte, error) {
	switch {
	case typ&fs.ModeSymlink != 0:
		return nil, errors.New(reasonSymlink)
	case !typ.IsRegular():
		return nil, errors.New("not a regular file")
	}
	f, err := root.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxFileSize {
		return nil, fmt.Errorf("larger than %d bytes", maxFileSize)
	}
	return b, nil
}

func isDefinitionFile(name string) bool {
	switch path.Ext(name) {
	case ".yaml", ".yml", ".json":
		return true
	}
	return false
}

// Unused は、置き場にあって、known のどの種類にも当たらないもの（名前を間違えたディレクトリなど）を返す。黙って
// 使わないままにしないために、報告に出す。
func (s Set) Unused(known []domain.DefinitionKind) []domain.DefinitionError {
	out := slices.Clone(s.stray)
	kinds := map[domain.DefinitionKind]bool{}
	for k := range s.files {
		kinds[k] = true
	}
	for k := range s.errs {
		kinds[k] = true
	}
	for _, k := range slices.Sorted(maps.Keys(kinds)) {
		if !slices.Contains(known, k) {
			out = append(out, domain.DefinitionError{Kind: k, File: string(k), Reason: fmt.Sprintf("unknown kind of definitions (known: %s)", joinKinds(known))})
		}
	}
	return out
}

func joinKinds(kinds []domain.DefinitionKind) string {
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = string(k)
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}
