package main

import (
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// delveDefinition は、外から置き換えることのできる、使う Delve のバージョンの定義。
var delveDefinition = registerDefinitions(delve.Kind())

// delveConfig は、env の Delve のディレクトリと定義に合わせた Delve の起動の設定。
func delveConfig(env Env) (delve.Config, error) {
	current, err := definitions.CurrentWhole(delveDefinition, env.Definitions)
	if err != nil {
		return delve.Config{}, err
	}
	cfg := delve.Config{Definition: current}
	if env.DelveDir != "" {
		cfg.Launcher = delve.DirLauncher(env.DelveDir)
	}
	return cfg, nil
}

// delveVersionEnv は、ビルドの計画に、ビルドのあとに入れる Delve のバージョンを書く環境変数。ビルドのコマンドは読まない。
const delveVersionEnv = "KAIDOKU_DELVE_VERSION"

// delveBuilder は、Builder の計画に、いまの定義で選ぶ Delve のバージョンを足す。Delve はビルドのあとに入れる（installDelve）ので、
// 選ぶ Delve が変わったら、前のビルドを使い回さずにビルドし直すようにする（domain.BuildPlan.SameBuild）。
type delveBuilder struct {
	port.Builder
	definition func() delve.Definition
}

// withDelve は、b を、env の定義の delveBuilder にする。
func withDelve(b port.Builder, env Env) (port.Builder, error) {
	current, err := definitions.CurrentWhole(delveDefinition, env.Definitions)
	if err != nil {
		return nil, err
	}
	return delveBuilder{Builder: b, definition: current}, nil
}

func (b delveBuilder) Plan(src domain.BuildSource, target string) (domain.BuildPlan, error) {
	p, err := b.Builder.Plan(src, target)
	if err != nil {
		return domain.BuildPlan{}, err
	}
	// その Go を追える Delve がないことは、Delve を入れるときにエラーにする。
	if v, err := b.definition().VersionFor("go" + src.GoVersion); err == nil {
		p.Command.Env = append(slices.Clone(p.Command.Env), delveVersionEnv+"="+v)
	}
	return p, nil
}
