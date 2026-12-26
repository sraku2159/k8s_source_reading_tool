package binfo

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// binaryYAML は、組み込みの読み方の定義（api/catalog/v1/binary.proto の BinaryCatalog を YAML で書いたもの）。
//
//go:embed binary.yaml
var binaryYAML []byte

// Definitions は、Go のバイナリの読み方のうち、Go のバージョンで変わる名前と場所（BinaryCatalog と同じ意味）。Builtin か
// Load で作り、作ったあとは書き換えない。
type Definitions struct {
	sections  []sectionNaming
	registers []domain.Candidate[goroutineRegister]
	fields    map[RuntimeField][]fieldName
	marks     []directMark
}

// sectionNaming は、DWARF のセクションの名前の頭と、中身の読み方の名前。
type sectionNaming struct {
	prefix string
	decode sectionDecode
}

// goroutineRegister は、今の goroutine を指すレジスタ。
type goroutineRegister struct {
	arch   Arch
	number uint8
}

// RuntimeField は、Go のバージョンで名前が変わる、runtime の型の項目。
type RuntimeField string

const (
	// ItabType は、itab の中の、中身の型の記述子へのポインタ。
	ItabType RuntimeField = "itab-type"
	// TypeSize は、型の記述子の中の、値の大きさ。
	TypeSize RuntimeField = "type-size"
	// PointerElem は、ポインタの型の記述子の中の、参照先の型の記述子へのポインタ。
	PointerElem RuntimeField = "pointer-elem"
)

var runtimeFields = []RuntimeField{ItabType, TypeSize, PointerElem}

// fieldName は、型と項目の名前の組。
type fieldName struct {
	typ, field string
}

// directMark は、型の記述子の1バイトの項目 fieldName の中の、interface の data に値を直接置く型に立つビット。
type directMark struct {
	fieldName
	bit uint8
}

// Kind は、バイナリの読み方を外から置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の「外部注入」）。
// 1つのファイルで、読み方をまるごと置き換える。
func Kind() definitions.Kind[Definitions] { return definitions.Whole("binary", Builtin, Load) }

// Builtin は、組み込みの読み方（binary.yaml）を返す。組み込みの定義が読めないのはプログラムのバグなので
// （テストで確かめる）、そのときは panic する。
func Builtin() Definitions {
	d, err := Load(binaryYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in binary definitions (binary.yaml): %v", err))
	}
	return d
}

// Load は、BinaryCatalog を YAML か JSON（protojson）で書いたファイルの中身を、確かめて Definitions に直す。
func Load(b []byte) (Definitions, error) {
	var c catalogv1.BinaryCatalog
	if err := catalogpb.Unmarshal(b, &c); err != nil {
		return Definitions{}, err
	}
	sections, err := sectionNamings(c.GetDebugSections())
	if err != nil {
		return Definitions{}, err
	}
	registers, err := goroutineRegisters(c.GetGoroutineRegisters())
	if err != nil {
		return Definitions{}, err
	}
	fields, err := runtimeFieldNames(c.GetRuntimeFields())
	if err != nil {
		return Definitions{}, err
	}
	marks, err := directMarks(c.GetDirectInterfaceMarks())
	if err != nil {
		return Definitions{}, err
	}
	return Definitions{sections: sections, registers: registers, fields: fields, marks: marks}, nil
}

func sectionNamings(ps []*catalogv1.DebugSectionNaming) ([]sectionNaming, error) {
	if len(ps) == 0 {
		return nil, fmt.Errorf("no debugSections: %w", domain.ErrInvalidArgument)
	}
	out := make([]sectionNaming, len(ps))
	for i, p := range ps {
		n := sectionNaming{prefix: p.GetPrefix(), decode: sectionDecode(p.GetDecode())}
		if !strings.HasPrefix(n.prefix, ".") {
			return nil, fmt.Errorf("debugSections[%d]: prefix %q does not start with a dot: %w", i, n.prefix, domain.ErrInvalidArgument)
		}
		if n.decode != decodePlain {
			return nil, fmt.Errorf("debugSections[%d] %q: unknown decode %q: %w", i, n.prefix, n.decode, domain.ErrInvalidArgument)
		}
		if slices.ContainsFunc(out[:i], func(o sectionNaming) bool { return o.prefix == n.prefix }) {
			return nil, fmt.Errorf("debugSections[%d]: duplicate prefix %q: %w", i, n.prefix, domain.ErrInvalidArgument)
		}
		out[i] = n
	}
	return out, nil
}

// maxRegister は、レジスタの DWARF の番号の上限。
const maxRegister = 31

func goroutineRegisters(ps []*catalogv1.GoroutineRegister) ([]domain.Candidate[goroutineRegister], error) {
	out := make([]domain.Candidate[goroutineRegister], len(ps))
	for i, p := range ps {
		conds, err := catalogpb.Conditions(p.GetConditions())
		if err != nil {
			return nil, fmt.Errorf("goroutineRegisters[%d] %q: %w", i, p.GetName(), err)
		}
		if j := slices.IndexFunc(conds, func(c domain.Condition) bool { return c.Fact != domain.FactGoVersion }); j >= 0 {
			return nil, fmt.Errorf("goroutineRegisters[%d] %q: condition %s: only %s can be used: %w", i, p.GetName(), conds[j], domain.FactGoVersion, domain.ErrInvalidArgument)
		}
		arch := Arch(p.GetArch())
		if arch != AMD64 && arch != ARM64 {
			return nil, fmt.Errorf("goroutineRegisters[%d] %q: unknown arch %q: %w", i, p.GetName(), arch, domain.ErrInvalidArgument)
		}
		if n := p.GetRegister(); p.Register == nil || n < 0 || n > maxRegister {
			return nil, fmt.Errorf("goroutineRegisters[%d] %q: register must be from 0 to %d: %w", i, p.GetName(), maxRegister, domain.ErrInvalidArgument)
		}
		out[i] = domain.Candidate[goroutineRegister]{ID: p.GetName(), When: conds, Value: goroutineRegister{arch: arch, number: uint8(p.GetRegister())}}
	}
	if err := domain.ValidateCandidates(out); err != nil {
		return nil, fmt.Errorf("goroutineRegisters: %w", err)
	}
	for _, arch := range []Arch{AMD64, ARM64} {
		if !slices.ContainsFunc(out, func(c domain.Candidate[goroutineRegister]) bool { return c.Value.arch == arch }) {
			return nil, fmt.Errorf("goroutineRegisters: no register for %s: %w", arch, domain.ErrInvalidArgument)
		}
	}
	return out, nil
}

func runtimeFieldNames(ps []*catalogv1.RuntimeField) (map[RuntimeField][]fieldName, error) {
	out := make(map[RuntimeField][]fieldName, len(ps))
	for i, p := range ps {
		name := RuntimeField(p.GetName())
		if !slices.Contains(runtimeFields, name) {
			return nil, fmt.Errorf("runtimeFields[%d]: unknown name %q: %w", i, name, domain.ErrInvalidArgument)
		}
		if _, ok := out[name]; ok {
			return nil, fmt.Errorf("runtimeFields[%d]: duplicate name %q: %w", i, name, domain.ErrInvalidArgument)
		}
		for j, n := range p.GetNames() {
			if n.GetType() == "" || n.GetField() == "" {
				return nil, fmt.Errorf("runtimeFields[%d] %q: names[%d]: type and field are required: %w", i, name, j, domain.ErrInvalidArgument)
			}
			out[name] = append(out[name], fieldName{typ: n.GetType(), field: n.GetField()})
		}
	}
	for _, name := range runtimeFields {
		if len(out[name]) == 0 {
			return nil, fmt.Errorf("runtimeFields: no names for %q: %w", name, domain.ErrInvalidArgument)
		}
	}
	return out, nil
}

func directMarks(ps []*catalogv1.DirectInterfaceMark) ([]directMark, error) {
	var out []directMark
	for i, p := range ps {
		if p.GetType() == "" || p.GetField() == "" {
			return nil, fmt.Errorf("directInterfaceMarks[%d]: type and field are required: %w", i, domain.ErrInvalidArgument)
		}
		if n := p.GetBit(); p.Bit == nil || n < 0 || n > 7 {
			return nil, fmt.Errorf("directInterfaceMarks[%d]: bit must be from 0 to 7: %w", i, domain.ErrInvalidArgument)
		}
		out = append(out, directMark{fieldName: fieldName{typ: p.GetType(), field: p.GetField()}, bit: uint8(p.GetBit())})
	}
	return out, nil
}

// register は、arch のバイナリを goVersion の Go（分からなければ空）でビルドしたときの、今の goroutine を指すレジスタの
// DWARF の番号を返す。合う定義がなければ ErrNotFound を包んだエラーを返す。
func (d Definitions) register(arch Arch, goVersion string) (uint8, error) {
	var facts domain.Facts
	if goVersion == "" {
		facts.SetUnknown(domain.FactGoVersion, "the binary has no Go version")
	} else {
		facts.Set(domain.FactGoVersion, goVersion)
	}
	ofArch := slices.DeleteFunc(slices.Clone(d.registers), func(c domain.Candidate[goroutineRegister]) bool { return c.Value.arch != arch })
	s := domain.SelectCandidate(ofArch, facts)
	if s.Chosen == nil {
		return 0, fmt.Errorf("register of the current goroutine on %s: %s: %w", arch, s.Reason(), ErrNotFound)
	}
	return s.Chosen.Value.number, nil
}

// GoroutineRegister は、今の goroutine（runtime.g）を指すレジスタの DWARF の番号を返す。
func (b *Binary) GoroutineRegister() (uint8, error) { return b.defs.register(b.Arch, b.GoVersion) }

// RuntimeField は、runtime の型の項目 name の位置を、バイナリの DWARF から引く。どの名前の項目もなければ ErrNotFound を
// 包んだエラーを返す。
func (b *Binary) RuntimeField(name RuntimeField) (Field, error) {
	for _, n := range b.defs.fields[name] {
		t, err := b.Type(n.typ)
		if err != nil {
			continue
		}
		if f, err := FieldOf(t, n.field); err == nil {
			return f, nil
		}
	}
	return Field{}, fmt.Errorf("runtime field %s: %w", name, ErrNotFound)
}
