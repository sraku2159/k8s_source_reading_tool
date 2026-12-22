// Package flagdoc は、port.FactSource の、起動オプションとそのデフォルトの値を調べる実装。起動オプションの一覧は
// port.FlagDocSource（ビルドしたバイナリの --help を読む internal/adapter/flagdocsource/help）から取る。
package flagdoc

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "flagdoc"

// Source は port.FactSource の実装。
type Source struct {
	flags port.FlagDocSource
}

var _ port.FactSource = Source{}

// New は、flags の起動オプションから事実を作る Source を返す。
func New(flags port.FlagDocSource) (Source, error) {
	if flags == nil {
		return Source{}, fmt.Errorf("flag facts: no flag source: %w", domain.ErrInvalidArgument)
	}
	return Source{flags: flags}, nil
}

// Kinds は port.FactSource を満たす。
func (s Source) Kinds() []domain.FactKind {
	return []domain.FactKind{domain.FactFlag, domain.FactFlagDefault}
}

// Facts は port.FactSource を満たす。
func (s Source) Facts(ctx context.Context, target domain.FactTarget, keys []domain.FactKey) (domain.Facts, error) {
	if err := ctx.Err(); err != nil {
		return domain.Facts{}, err
	}
	if len(keys) == 0 {
		return domain.Facts{}, nil
	}
	flags, err := s.flags.Flags(ctx, target.Component, target.Source)
	if err != nil {
		return domain.Facts{}, fmt.Errorf("flag facts: %w", err)
	}
	return factsOf(flags, keys), nil
}

// factsOf は、起動オプションの一覧 flags から、keys の事実を作る。
func factsOf(flags []domain.FlagDoc, keys []domain.FactKey) domain.Facts {
	byName := make(map[string]domain.FlagDoc, len(flags))
	for _, f := range flags {
		byName[f.Name] = f
	}
	var out domain.Facts
	for _, k := range keys {
		kind, subject := k.Split()
		name, ok := strings.CutPrefix(subject, "--")
		if !ok || name == "" {
			out.SetUnknown(k, fmt.Sprintf("%q is not a flag like --name", subject))
			continue
		}
		f, ok := byName[name]
		switch {
		case !ok:
			out.SetAbsent(k)
		case kind == domain.FactFlagDefault:
			out.Set(k, unquote(f.Default))
		default:
			out.Set(k, f.Description)
		}
	}
	return out
}

// unquote は、pflag が文字列のデフォルトの値に付ける引用符を外す。引用符がなければ、そのまま返す。
func unquote(value string) string {
	if !strings.HasPrefix(value, `"`) {
		return value
	}
	if v, err := strconv.Unquote(value); err == nil {
		return v
	}
	return value
}
