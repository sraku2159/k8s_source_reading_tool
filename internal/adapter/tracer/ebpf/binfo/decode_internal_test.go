package binfo

import (
	"errors"
	"reflect"
	"testing"
)

// Go のコンパイラが出す形の場所の式を Pieces に直し、それ以外は ErrNoLocation にする。フレームの基準は、式が
// 使うときだけ求める。
func TestDecodeLocation(t *testing.T) {
	cfaErr := errors.New("no cfa")
	for _, c := range []struct {
		name     string
		expr     []byte
		cfa      cfaFunc
		want     Location
		err      error
		cfaCalls int
	}{
		{name: "register", expr: []byte{opReg0 + 3}, want: Location{Pieces: []Piece{{InReg: true, Reg: 3}}}},
		{name: "regx", expr: []byte{opRegx, 17}, want: Location{Pieces: []Piece{{InReg: true, Reg: 17}}}},
		{name: "breg", expr: []byte{opBreg0 + 7, 0x10}, want: Location{Pieces: []Piece{{Reg: 7, Offset: 16}}}},
		{name: "negative breg", expr: []byte{opBreg0 + 7, 0x78}, want: Location{Pieces: []Piece{{Reg: 7, Offset: -8}}}},
		{name: "call frame cfa", expr: []byte{opCallFrameCFA}, want: Location{Pieces: []Piece{{Reg: 7, Offset: 24}}}, cfaCalls: 1},
		{name: "fbreg", expr: []byte{opFbreg, 0x08}, want: Location{Pieces: []Piece{{Reg: 7, Offset: 32}}}, cfaCalls: 1},
		{name: "cfa error", expr: []byte{opFbreg, 0x08}, cfa: func() (int, int64, error) { return 0, 0, cfaErr }, err: cfaErr, cfaCalls: 1},
		{name: "consts plus", expr: []byte{opBreg0 + 7, 0x08, opConsts, 0x04, opPlus}, want: Location{Pieces: []Piece{{Reg: 7, Offset: 12}}}},
		{name: "plus uconst", expr: []byte{opBreg0 + 7, 0x08, opPlusUconst, 0x04}, want: Location{Pieces: []Piece{{Reg: 7, Offset: 12}}}},
		{
			name: "pieces",
			expr: []byte{opReg0, opPiece, 8, opBreg0 + 7, 0x10, opPiece, 8},
			want: Location{Pieces: []Piece{{InReg: true, Reg: 0, Size: 8}, {Reg: 7, Offset: 16, Size: 8}}},
		},
		{name: "piece without location", expr: []byte{opPiece, 8, opReg0, opPiece, 8}, err: ErrNoLocation},
		{name: "mixed pieces", expr: []byte{opReg0, opPiece, 8, opReg0 + 1}, err: ErrNoLocation},
		{name: "consts without plus", expr: []byte{opBreg0 + 7, 0x08, opConsts, 0x04}, err: ErrNoLocation},
		{name: "consts with other op", expr: []byte{opBreg0 + 7, 0x08, opConsts, 0x04, opPlusUconst}, err: ErrNoLocation},
		{name: "offset on register", expr: []byte{opReg0, opPlusUconst, 0x04}, err: ErrNoLocation},
		{name: "offset with nothing", expr: []byte{opPlusUconst, 0x04}, err: ErrNoLocation},
		{name: "unknown op", expr: []byte{0x96}, err: ErrNoLocation},
		{name: "empty", expr: nil, err: ErrNoLocation},
	} {
		t.Run(c.name, func(t *testing.T) {
			calls := 0
			cfa := c.cfa
			if cfa == nil {
				cfa = func() (int, int64, error) { return 7, 24, nil }
			}
			got, err := decodeLocation(c.expr, func() (int, int64, error) { calls++; return cfa() })
			if c.err != nil {
				if !errors.Is(err, c.err) {
					t.Errorf("err = %v, want %v", err, c.err)
				}
			} else if err != nil || !reflect.DeepEqual(got, c.want) {
				t.Errorf("decodeLocation(%x) = %+v, %v, want %+v", c.expr, got, err, c.want)
			}
			if calls != c.cfaCalls {
				t.Errorf("cfa called %d times, want %d", calls, c.cfaCalls)
			}
		})
	}
}
