package expr

import "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"

// Compile は、CompileWithValues から値を記録する手順を除いたもの。式の翻訳だけを確かめるテストで使う
// （値の手順が入ると、命令の数や場所の数を比べるテストが値の分だけ変わるため）。
func Compile(b *binfo.Binary, vars []binfo.Var, condition string, extract []string) (*Program, error) {
	c, err := compileExprs(b, vars, condition, extract)
	if err != nil {
		return nil, err
	}
	return c.p, nil
}
