package binfo

import (
	"bytes"
	"errors"
	"testing"
)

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
		{name: "zdebug name of Go 1.18 and before", sections: map[string][]byte{".zdebug_frame": frame}, look: ".debug_frame", want: frame},
		{name: "plain name wins over zdebug", sections: map[string][]byte{".debug_frame": frame, ".zdebug_frame": []byte("other")}, look: ".debug_frame", want: frame},
		{name: "no section", sections: map[string][]byte{".debug_info": frame}, look: ".debug_frame", want: nil},
		{name: "read error is not hidden by another name", sections: map[string][]byte{".debug_frame": nil, ".zdebug_frame": frame}, readErr: map[string]error{".debug_frame": errRead}, look: ".debug_frame", wantErr: true},
		{name: "not a DWARF name", sections: map[string][]byte{".gopclntab": frame}, look: ".gopclntab", want: frame},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := findSection(Builtin().sections, tt.look, func(n string) ([]byte, bool, error) {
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
