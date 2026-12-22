package binfo

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

// sectionDecode は、DWARF のセクションの中身の読み方の名前。
type sectionDecode string

const (
	// decodePlain は、中身をそのまま使う。SHF_COMPRESSED のセクションは debug/elf の Data が展開する。
	decodePlain sectionDecode = "plain"
	// decodeZlibHeader は、"ZLIB"、展開した大きさ（8バイトのビッグエンディアン）、zlib の順に書かれた中身を展開する。
	decodeZlibHeader sectionDecode = "zlib-header"
)

// sectionDecoders は、読み方の名前から実装を引く表。
var sectionDecoders = map[sectionDecode]func([]byte) ([]byte, error){
	decodePlain:      func(b []byte) ([]byte, error) { return b, nil },
	decodeZlibHeader: decodeZdebug,
}

// findSection は、DWARF の節 name（.debug_ で始まる名前）の中身を、namings の名前の付け方の順に read で探して返す。
// read は、名前の節の中身と、その名前の節があるかを返す。どの名前の節もなければ nil と nil を返す。見つかった節が
// 読めない、直せないときは誤りを返す（ほかの名前は探さない）。.debug_ で始まらない名前は、そのまま1回だけ探す。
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
		out, err := sectionDecoders[a.decode](data)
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
