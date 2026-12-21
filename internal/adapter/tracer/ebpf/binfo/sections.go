package binfo

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

// sectionAliases は、DWARF の節の名前（.debug_ で始まる名前）と、同じ節をバイナリが書きうるほかの名前と、その中身の
// 読み方の組。名前で探す節（.debug_frame など）は、この表の順に探し、最初に見つかった名前の中身を読み方で直して使う。
// 新しい書き方の節を読むときは、この表に1行足す（docs/decisions/0035-version-differences.md）。
//
//   - .debug_<名前>: Go 1.19 から（ELF）。圧縮するときは SHF_COMPRESSED にし、名前は変えない。debug/elf の Data が展開する。
//   - .zdebug_<名前>: Go 1.18 まで。圧縮した節の名前を .zdebug_ で始め、中身は "ZLIB"、展開した大きさ（8バイトの
//     ビッグエンディアン）、zlib の順にする（https://github.com/golang/go/blob/go1.18/src/cmd/link/internal/ld/dwarf.go
//     の compressedSegName と、https://github.com/golang/go/blob/go1.18/src/cmd/link/internal/ld/data.go の compressSyms）。
var sectionAliases = []struct {
	prefix string
	decode func([]byte) ([]byte, error)
}{
	{prefix: ".debug_", decode: func(b []byte) ([]byte, error) { return b, nil }},
	{prefix: ".zdebug_", decode: decodeZdebug},
}

// findSection は、DWARF の節 name（.debug_ で始まる名前）の中身を、sectionAliases の順に read で探して返す。
// read は、名前の節の中身と、その名前の節があるかを返す。どの名前の節もなければ nil と nil を返す。見つかった節が
// 読めない、直せないときは誤りを返す（ほかの名前は探さない）。.debug_ で始まらない名前は、そのまま1回だけ探す。
func findSection(name string, read func(string) ([]byte, bool, error)) ([]byte, error) {
	rest, ok := strings.CutPrefix(name, ".debug_")
	if !ok {
		data, _, err := read(name)
		return data, err
	}
	for _, a := range sectionAliases {
		n := a.prefix + rest
		data, found, err := read(n)
		if !found {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read section %s: %w", n, err)
		}
		out, err := a.decode(data)
		if err != nil {
			return nil, fmt.Errorf("decode section %s: %w", n, err)
		}
		return out, nil
	}
	return nil, nil
}

// zdebugHeader は .zdebug_ の節の先頭の印。
const zdebugHeader = "ZLIB"

// decodeZdebug は、.zdebug_ の節の中身（"ZLIB"、展開した大きさの8バイトのビッグエンディアン、zlib）を展開する。
// 展開した大きさが先頭に書いた大きさと違えば誤りを返す。
func decodeZdebug(b []byte) ([]byte, error) {
	if len(b) < len(zdebugHeader)+8 || string(b[:len(zdebugHeader)]) != zdebugHeader {
		return nil, fmt.Errorf("not a zlib-compressed section (no %q header)", zdebugHeader)
	}
	size := binary.BigEndian.Uint64(b[len(zdebugHeader):])
	r, err := zlib.NewReader(bytes.NewReader(b[len(zdebugHeader)+8:]))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	// 先頭の大きさを信じすぎない（大きすぎる値で確保しない）。1バイト多く読んで、大きさが合うかを確かめる。
	out, err := io.ReadAll(io.LimitReader(r, int64(min(size, 1<<32))+1))
	if err != nil {
		return nil, err
	}
	if uint64(len(out)) != size {
		return nil, fmt.Errorf("decompressed %d bytes, header says %d", len(out), size)
	}
	return out, nil
}
