package binfo

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"testing"
)

// zdebug は、Go 1.18 までのリンカーと同じ形（"ZLIB"、大きさ、zlib）で data を包む。
func zdebug(t *testing.T, data []byte, size uint64) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("ZLIB")
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], size)
	buf.Write(n[:])
	z := zlib.NewWriter(&buf)
	if _, err := z.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFindSection(t *testing.T) {
	frame := []byte("frame data")
	errRead := errors.New("read failed")
	tests := []struct {
		name     string
		sections map[string][]byte
		readErr  map[string]error
		look     string
		want     []byte
		wantErr  bool
	}{
		{name: "plain name", sections: map[string][]byte{".debug_frame": frame}, look: ".debug_frame", want: frame},
		{name: "zdebug name of Go 1.18 and before", sections: map[string][]byte{".zdebug_frame": zdebug(t, frame, uint64(len(frame)))}, look: ".debug_frame", want: frame},
		{name: "plain name wins over zdebug", sections: map[string][]byte{".debug_frame": frame, ".zdebug_frame": []byte("broken")}, look: ".debug_frame", want: frame},
		{name: "no section", sections: map[string][]byte{".debug_info": frame}, look: ".debug_frame", want: nil},
		{name: "broken zdebug", sections: map[string][]byte{".zdebug_loc": []byte("ZLIBxxxxxxxxnot zlib")}, look: ".debug_loc", wantErr: true},
		{name: "size mismatch", sections: map[string][]byte{".zdebug_loc": zdebug(t, frame, 3)}, look: ".debug_loc", wantErr: true},
		{name: "read error is not hidden by another name", sections: map[string][]byte{".debug_frame": nil, ".zdebug_frame": zdebug(t, frame, uint64(len(frame)))}, readErr: map[string]error{".debug_frame": errRead}, look: ".debug_frame", wantErr: true},
		{name: "not a DWARF name", sections: map[string][]byte{".gopclntab": frame}, look: ".gopclntab", want: frame},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := findSection(builtinDefinitions().sections, tt.look, func(n string) ([]byte, bool, error) {
				data, ok := tt.sections[n]
				return data, ok, tt.readErr[n]
			})
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error %v", err, tt.wantErr)
			}
			if !bytes.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDecodeZdebugRejectsHeaderless(t *testing.T) {
	if _, err := decodeZdebug([]byte("ZLI")); err == nil {
		t.Error("got no error for a short section, want an error")
	}
	if _, err := decodeZdebug([]byte("GZIP00000000")); err == nil {
		t.Error("got no error for a wrong header, want an error")
	}
}
