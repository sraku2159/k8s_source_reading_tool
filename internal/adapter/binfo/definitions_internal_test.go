package binfo

import (
	"errors"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 組み込みの読み方（binary.yaml）。見つからない名前は次の候補に移るか、値を記録しないだけなので、誤字に気づけるよう、
// すべて比べる。
func TestBuiltinDefinitions(t *testing.T) {
	want := Definitions{
		sections: []sectionNaming{{prefix: ".debug_", decode: decodePlain}, {prefix: ".zdebug_", decode: decodePlain}},
		registers: []domain.Candidate[goroutineRegister]{
			{ID: "amd64-r14", Value: goroutineRegister{arch: AMD64, number: 14}},
			{ID: "arm64-r28", Value: goroutineRegister{arch: ARM64, number: 28}},
		},
		fields: map[RuntimeField][]fieldName{
			ItabType:    {{typ: "internal/abi.ITab", field: "Type"}, {typ: "runtime.itab", field: "_type"}},
			TypeSize:    {{typ: "internal/abi.Type", field: "Size_"}, {typ: "runtime._type", field: "size"}},
			PointerElem: {{typ: "internal/abi.PtrType", field: "Elem"}, {typ: "runtime.ptrtype", field: "elem"}},
		},
		marks: []directMark{
			{fieldName: fieldName{typ: "internal/abi.Type", field: "TFlag"}, bit: 5},
			{fieldName: fieldName{typ: "internal/abi.Type", field: "Kind_"}, bit: 5},
			{fieldName: fieldName{typ: "runtime._type", field: "kind"}, bit: 5},
		},
	}
	if got := Builtin(); !reflect.DeepEqual(got, want) {
		t.Errorf("Builtin =\n%+v\nwant\n%+v", got, want)
	}
}

// 組み込みの読み方では、Go のバージョンが分からなくても、アーキテクチャだけでレジスタが決まる。
func TestBuiltinGoroutineRegister(t *testing.T) {
	for _, goVersion := range []string{"", "go1.15.15", "go1.27.4"} {
		for arch, want := range map[Arch]uint8{AMD64: 14, ARM64: 28} {
			if got, err := Builtin().register(arch, goVersion); err != nil || got != want {
				t.Errorf("register(%s, %q) = %d, %v; want %d", arch, goVersion, got, err, want)
			}
		}
	}
}

// validDefinitions は、組み込みとは違う読み方。
const validDefinitions = `
debugSections:
  - {prefix: .other_, decode: plain}
goroutineRegisters:
  - name: new
    arch: amd64
    conditions: [{fact: "go:version", op: go-at-least, value: "1.17"}]
    register: 0
  - {name: other, arch: arm64, register: 27}
runtimeFields:
  - {name: itab-type, names: [{type: a.Itab, field: T}]}
  - {name: type-size, names: [{type: a.Type, field: S}]}
  - {name: pointer-elem, names: [{type: a.Ptr, field: E}]}
directInterfaceMarks:
  - {type: a.Type, field: Flag, bit: 0}
`

func TestRegisterChecksTheGoVersion(t *testing.T) {
	d, err := Load([]byte(validDefinitions))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := d.register(AMD64, "go1.17.3"); err != nil || got != 0 {
		t.Errorf("register(amd64, go1.17.3) = %d, %v; want 0", got, err)
	}
	if got, err := d.register(ARM64, "go1.16.15"); err != nil || got != 27 {
		t.Errorf("register(arm64, go1.16.15) = %d, %v; want 27", got, err)
	}
	for _, tc := range []struct {
		arch      Arch
		goVersion string
	}{{AMD64, "go1.16.15"}, {AMD64, ""}} {
		if got, err := d.register(tc.arch, tc.goVersion); !errors.Is(err, ErrNotFound) {
			t.Errorf("register(%s, %q) = %d, %v; want ErrNotFound", tc.arch, tc.goVersion, got, err)
		}
	}
}

func TestLoadDefinitionsRejectsInvalidFiles(t *testing.T) {
	for name, change := range map[string][2]string{
		"unknown field":         {"prefix: .other_", "prfix: .other_"},
		"no section":            {"  - {prefix: .other_, decode: plain}\n", ""},
		"prefix without a dot":  {".other_", "other_"},
		"unknown decode":        {"decode: plain", "decode: lz4"},
		"unknown arch":          {"arch: amd64", "arch: riscv64"},
		"no register":           {"    register: 0\n", ""},
		"register out of range": {"register: 0", "register: 32"},
		"no register for arm64": {"  - {name: other, arch: arm64, register: 27}\n", ""},
		"no register name":      {"name: new", `name: ""`},
		"other fact":            {"go:version", "file:go.mod"},
		"invalid condition":     {`value: "1.17"`, `value: "new"`},
		"unknown runtime field": {"name: itab-type", "name: itab-kind"},
		"duplicate runtime field": {"  - {name: type-size, names: [{type: a.Type, field: S}]}\n",
			"  - {name: type-size, names: [{type: a.Type, field: S}]}\n  - {name: type-size, names: [{type: a.Type, field: S}]}\n"},
		"missing runtime field": {"  - {name: type-size, names: [{type: a.Type, field: S}]}\n", ""},
		"name without a field":  {"{type: a.Ptr, field: E}", "{type: a.Ptr}"},
		"mark without a field":  {"{type: a.Type, field: Flag, bit: 0}", "{type: a.Type, bit: 0}"},
		"mark without a bit":    {", bit: 0", ""},
		"bit out of range":      {"bit: 0", "bit: 8"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(validDefinitions, change[0]) {
				t.Fatalf("%q is not in the valid definitions", change[0])
			}
			if d, err := Load([]byte(strings.Replace(validDefinitions, change[0], change[1], 1))); err == nil {
				t.Errorf("Load = %+v, want an error", d)
			}
		})
	}
}

// Opener は、開くたびに、いまの読み方を使う。nil は組み込みの読み方。
func TestOpenerUsesTheCurrentDefinitions(t *testing.T) {
	path := testtarget.Binary(t, testtarget.Build{Optimized: true})
	builtin, err := Builtin().register(Arch(runtime.GOARCH), "")
	if err != nil {
		t.Skipf("no register for this architecture: %v", err)
	}
	external := strings.NewReplacer("register: 0", "register: 5", "register: 27", "register: 5").Replace(validDefinitions)
	d := Builtin()
	current := Opener(func() Definitions { return d })
	for _, tc := range []struct {
		name string
		open Opener
		defs Definitions
		want uint8
	}{
		{"nil", nil, Builtin(), builtin},
		{"built-in", current, Builtin(), builtin},
		{"external", current, mustLoad(t, external), 5},
	} {
		d = tc.defs
		bin, err := tc.open.Open(path)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got, err := bin.GoroutineRegister(); err != nil || got != tc.want {
			t.Errorf("%s: GoroutineRegister = %d, %v; want %d", tc.name, got, err, tc.want)
		}
		bin.Close()
	}
}

func mustLoad(t *testing.T, yaml string) Definitions {
	t.Helper()
	d, err := Load([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	return d
}
