package binfo_test

import (
	"go/version"
	"os"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
)

// 値を interface の data に直接置く型は、型の記述子のビットで決まる。大きさ 0 のフィールドとポインタ1つだけの構造体は、Go 1.26
// からそう置くようになった（#932）。
func TestDirectInterface(t *testing.T) {
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			bin := open(t, b)
			for name, want := range map[string]bool{
				"*main.owner": true, "main.hooks": true, "main.wide": false, "main.code": false,
				"main.lead": version.Compare(bin.GoVersion, "go1.26") >= 0,
			} {
				addr, _, err := bin.RuntimeType(name)
				if err != nil {
					t.Fatal(err)
				}
				for range 2 { // 2回目は、覚えた答え
					if got, ok := bin.DirectInterface(addr); !ok || got != want {
						t.Errorf("%s: DirectInterface = %v, %v; want %v", name, got, ok, want)
					}
				}
			}
			if _, ok := bin.DirectInterface(1); ok {
				t.Error("DirectInterface of an address outside the binary is known")
			}
		})
	}
}

// 見るビットを書いていない読み方と、書いた項目がバイナリにない読み方では、分からないと答える。
func TestDirectInterfaceWithoutMarks(t *testing.T) {
	builtin, err := os.ReadFile("binary.yaml")
	if err != nil {
		t.Fatal(err)
	}
	base, _, found := strings.Cut(string(builtin), "directInterfaceMarks:")
	if !found {
		t.Fatal("binary.yaml has no directInterfaceMarks")
	}
	for name, yaml := range map[string]string{
		"none":    base,
		"unknown": base + "directInterfaceMarks: [{type: a.Type, field: Flag, bit: 0}]\n",
	} {
		t.Run(name, func(t *testing.T) {
			defs, err := binfo.Load([]byte(yaml))
			if err != nil {
				t.Fatal(err)
			}
			bin, err := binfo.OpenWith(testtarget.Binary(t, testtarget.Build{}), defs)
			if err != nil {
				t.Fatal(err)
			}
			defer bin.Close()
			addr, _, err := bin.RuntimeType("*main.owner")
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := bin.DirectInterface(addr); ok {
				t.Error("DirectInterface is known without marks")
			}
		})
	}
}

// ビットの場所が変わる前の Go（1.20 までの runtime._type、1.21 からの internal/abi.Type）でも読める。前の Go は
// KAIDOKU_BINFO_GO_VERSIONS に挙げて確かめる。
// 例: KAIDOKU_BINFO_GO_VERSIONS=go1.10.8,go1.17.13,go1.20.14,go1.22.12 go test -run OldGoDirect ./internal/adapter/binfo
func TestOldGoDirectInterface(t *testing.T) {
	for _, tc := range testtarget.Toolchains() {
		t.Run("go="+tc, func(t *testing.T) {
			bin, err := binfo.Open(testtarget.OldGo(t, tc, "amd64"))
			if err != nil {
				t.Fatal(err)
			}
			defer bin.Close()
			for name, want := range map[string]bool{"*main.pod": true, "int": false} {
				addr, _, err := bin.RuntimeType(name)
				if err != nil {
					t.Fatal(err)
				}
				if got, ok := bin.DirectInterface(addr); !ok || got != want {
					t.Errorf("%s: DirectInterface = %v, %v; want %v", name, got, ok, want)
				}
			}
		})
	}
}
