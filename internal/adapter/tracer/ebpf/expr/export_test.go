package expr

import (
	"debug/dwarf"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
)

// TypeName は typeName。値の型名の決まりを確かめるテストで使う。
func TypeName(t dwarf.Type) string { return typeName(t) }

// Compile は、CompileWithValues から値を記録する手順を除いたもの。式の翻訳だけを確かめるテストで使う
// （値の手順が入ると、命令の数や場所の数を比べるテストが値の分だけ変わるため）。
func Compile(b *binfo.Binary, vars []binfo.Var, condition string, extract []string) (*Program, error) {
	c, err := compileExprs(b, vars, condition, extract)
	if err != nil {
		return nil, err
	}
	return c.p, nil
}
