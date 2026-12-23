package binfo

import (
	"fmt"
	"strings"
)

// sectionDecode は、DWARF のセクションの中身の読み方の名前。
type sectionDecode string

// decodePlain は、debug/elf の Data が返す中身をそのまま使う。圧縮したセクション（SHF_COMPRESSED のものと、"ZLIB" で始まる
// .zdebug_ のもの）は Data が展開して返すので、ここでは展開しない
// （https://github.com/golang/go/blob/go1.27.4/src/debug/elf/file.go の Section.Open）。
const decodePlain sectionDecode = "plain"

// findSection は、DWARF の節 name（.debug_ で始まる名前）の中身を、namings の名前の付け方の順に read で探して返す。
// read は、名前の節の中身と、その名前の節があるかを返す。どの名前の節もなければ nil と nil を返す。見つかった節が
// 読めないときは誤りを返す（ほかの名前は探さない）。.debug_ で始まらない名前は、そのまま1回だけ探す。
func findSection(namings []sectionNaming, name string, read func(string) ([]byte, bool, error)) ([]byte, error) {
	rest, ok := strings.CutPrefix(name, ".debug_")
	if !ok {
		data, _, err := read(name)
		return data, err
	}
	for _, a := range namings {
		n := a.prefix + rest
		data, found, err := read(n)
		if !found {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read section %s: %w", n, err)
		}
		return data, nil
	}
	return nil, nil
}
