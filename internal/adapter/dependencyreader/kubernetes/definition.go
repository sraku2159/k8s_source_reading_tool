package kubernetes

import (
	_ "embed"
	"fmt"
	"io/fs"
	"regexp"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// dependenciesYAML は、組み込みの読み方（api/catalog/v1/dependency.proto の DependencyCatalog を YAML で書いたもの）。
//
//go:embed dependencies.yaml
var dependenciesYAML []byte

// Format は、依存の情報のファイルの読み方の名前。
type Format string

const (
	// FormatDependenciesYAML は、build/dependencies.yaml の形。書いてあるすべての依存を読める。
	FormatDependenciesYAML Format = "dependencies-yaml"
	// FormatLine は、File.Name の依存だけを、File.Pattern に当たる最初の行から読む。
	FormatLine Format = "line"
)

// File は、依存の情報のファイルと、その読み方。
type File struct {
	// Path は、依存元のソースコードのディレクトリからの相対パス（/ 区切り）。
	Path   string
	Format Format
	// Name と Pattern は、FormatLine で読む依存の名前と、バージョンをかっこで囲んだ行の正規表現。ほかでは空。
	Name    string
	Pattern *regexp.Regexp
}

// Kind は、依存のバージョンの読み方を外から置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の「外部注入」）。
// 外のファイルは、組み込みの読み方をまるごと置き換える。
func Kind() definitions.Kind[[]File] {
	return definitions.Whole("dependencies", Files, LoadFiles)
}

// Files は、組み込みの読み方（dependencies.yaml）を、読む順に返す。呼ぶたびに新しい値を返す。組み込みの定義が読めないのは
// プログラムのバグなので（テストで確かめる）、そのときは panic する。
func Files() []File {
	files, err := LoadFiles(dependenciesYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in dependency files (dependencies.yaml): %v", err))
	}
	return files
}

// LoadFiles は、DependencyCatalog を YAML か JSON（protojson）で書いたファイルの中身を、読み方に直す。知らない項目、知らない
// 読み方、依存元のソースコードの外を指すパスはエラーにする。
func LoadFiles(b []byte) ([]File, error) {
	var c catalogv1.DependencyCatalog
	if err := catalogpb.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("dependency files: %w", err)
	}
	if len(c.GetFiles()) == 0 {
		return nil, fmt.Errorf("dependency files: no files: %w", domain.ErrInvalidArgument)
	}
	files := make([]File, 0, len(c.GetFiles()))
	for i, p := range c.GetFiles() {
		f, err := loadFile(p)
		if err != nil {
			return nil, fmt.Errorf("dependency files: files[%d] %q: %w", i, p.GetPath(), err)
		}
		files = append(files, f)
	}
	return files, nil
}

func loadFile(p *catalogv1.DependencyFile) (File, error) {
	f := File{Path: p.GetPath(), Format: Format(p.GetFormat()), Name: p.GetName()}
	if !fs.ValidPath(f.Path) || f.Path == "." {
		return File{}, fmt.Errorf("path is not a file inside the source: %w", domain.ErrInvalidArgument)
	}
	switch f.Format {
	case FormatDependenciesYAML:
		if p.GetName() != "" || p.GetPattern() != "" {
			return File{}, fmt.Errorf("write name and pattern only for the format %s: %w", FormatLine, domain.ErrInvalidArgument)
		}
	case FormatLine:
		if f.Name == "" {
			return File{}, fmt.Errorf("the format %s needs a name: %w", FormatLine, domain.ErrInvalidArgument)
		}
		var err error
		if f.Pattern, err = catalogpb.Pattern(p.GetPattern()); err != nil {
			return File{}, err
		}
	default:
		return File{}, fmt.Errorf("unknown format %q (known: %s, %s): %w", f.Format, FormatDependenciesYAML, FormatLine, domain.ErrInvalidArgument)
	}
	return f, nil
}

// find は、中身 content から name のバージョンと、それを書いた行（1から数える）を返す。
func (f File) find(content, name string) (version string, line int, ok bool) {
	if f.Format == FormatLine {
		if name != f.Name {
			return "", 0, false
		}
		return findLine(content, f.Pattern)
	}
	return findItem(content, name)
}
