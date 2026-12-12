package gopls

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// fileURI は絶対パスを file の URI にする。
func fileURI(abs string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String()
}

// uriPath は file の URI を絶対パスにする。
func uriPath(uri string) (string, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return "", err
	}
	if u.Scheme != "file" || !filepath.IsAbs(u.Path) {
		return "", fmt.Errorf("not a file URI: %q", uri)
	}
	return filepath.FromSlash(u.Path), nil
}

// relInside は、abs が root（シンボリックリンクを解いた絶対パス）の中にあれば、root からの相対パス（/ 区切り）を返す。
// 結果の位置では gopls が返すパスをそのまま比べる。gopls は作業ツリーを root のパスで開くので、作業ツリーの中の
// ファイルは root から始まるパスで返る。
func relInside(root, abs string) (string, bool) {
	rel, err := filepath.Rel(root, filepath.Clean(abs))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

var errOutOfRange = errors.New("position out of range")

// lineText は1から数える行の中身（改行を除く）を返す。
func lineText(text string, line int) (string, error) {
	if line < 1 {
		return "", errOutOfRange
	}
	for i := 1; i < line; i++ {
		nl := strings.IndexByte(text, '\n')
		if nl < 0 {
			return "", errOutOfRange
		}
		text = text[nl+1:]
	}
	if nl := strings.IndexByte(text, '\n'); nl >= 0 {
		text = text[:nl]
	}
	return strings.TrimSuffix(text, "\r"), nil
}

// byteColumnToUTF16 は、1から数えるバイトの列を、0から数える UTF-16 の位置にする。
// 行の終わり（行の長さ + 1）までを受け付ける。
func byteColumnToUTF16(text string, line, column int) (int, error) {
	l, err := lineText(text, line)
	if err != nil {
		return 0, err
	}
	if column < 1 || column-1 > len(l) {
		return 0, errOutOfRange
	}
	n := 0
	for _, r := range l[:column-1] {
		n += utf16Len(r)
	}
	return n, nil
}

// utf16ToByteColumn は、0から数える UTF-16 の位置を、1から数えるバイトの列にする。
func utf16ToByteColumn(text string, line, character int) (int, error) {
	l, err := lineText(text, line)
	if err != nil {
		return 0, err
	}
	n := 0
	for i, r := range l {
		if n >= character {
			return i + 1, nil
		}
		n += utf16Len(r)
	}
	if n >= character {
		return len(l) + 1, nil
	}
	return 0, errOutOfRange
}

func utf16Len(r rune) int {
	if r == utf8.RuneError {
		return 1
	}
	if r >= 0x10000 {
		return 2
	}
	return 1
}
