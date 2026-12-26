package process

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// editedPathElements は、書き換えたファイルを見分けるのに使う、パスの後ろの要素の数（<バージョンの ID>/files/<番号>.go）。go は、
// コンパイルエラーのファイルを、go を実行したディレクトリからの相対パスで書く。そのディレクトリはビルドの方法で違うので、パスの
// 後ろだけで見分ける。
const editedPathElements = 3

// editedNames は、ビルドのログの行の中の、書き換えを置いたファイルのパスを、もとのファイルのパス（リポジトリからの相対パス）に
// 直す関数を返す。go build -overlay は、コンパイルエラーを、重ねたファイルのパスで書くため。書き換えのないビルドでは nil を返す。
func editedNames(src domain.BuildSource) (func(string) string, error) {
	if src.Overlay == "" {
		return nil, nil
	}
	b, err := os.ReadFile(src.Overlay)
	if err != nil {
		return nil, fmt.Errorf("name the edited files in the log: %w", err)
	}
	files, err := domain.ParseGoOverlayJSON(src.Dir, b)
	if err != nil {
		return nil, fmt.Errorf("name the edited files in the log: %w", err)
	}
	type name struct {
		written  *regexp.Regexp
		original string
	}
	names := make([]name, 0, len(files))
	for _, f := range files {
		names = append(names, name{
			written:  regexp.MustCompile(`(?:[^\s:"'=,()]*/)?` + regexp.QuoteMeta(pathTail(f.File, editedPathElements)) + `\b`),
			original: f.Path,
		})
	}
	return func(line string) string {
		for _, n := range names {
			line = n.written.ReplaceAllLiteralString(line, n.original)
		}
		return line
	}, nil
}

// pathTail は、パス p の後ろの n 個の要素を返す。
func pathTail(p string, n int) string {
	tail := filepath.Base(p)
	for dir := filepath.Dir(p); n > 1; dir, n = filepath.Dir(dir), n-1 {
		tail = filepath.Join(filepath.Base(dir), tail)
	}
	return tail
}
