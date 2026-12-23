// Package helpoutput は、port.FactSource の、ビルドしたバイナリの --help の答えをそのまま返す実装。コンポーネントの定義の
// 環境変数（domain.ComponentDefinition.Env）を渡さずに実行し、環境変数がないと何も答えずに終わるバイナリを見分ける
// （docs/decisions/0036-dynamic-capabilities.md の「環境変数」）。起動オプションを調べるのは flagdoc と flagprobe。
package helpoutput

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdocsource/help"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "helpoutput"

// Locate は、target をビルドしたバイナリの絶対パスを返す。まだビルドしていなくても、できる場所を返してよい。
type Locate func(ctx context.Context, target domain.FactTarget) (string, error)

// Source は port.FactSource の実装。
type Source struct {
	locate Locate
}

var _ port.FactSource = Source{}

// New は、locate の返すバイナリを実行する Source を返す。
func New(locate Locate) (Source, error) {
	if locate == nil {
		return Source{}, fmt.Errorf("help output: no locate: %w", domain.ErrInvalidArgument)
	}
	return Source{locate: locate}, nil
}

// Kinds は port.FactSource を満たす。
func (s Source) Kinds() []domain.FactKind { return []domain.FactKind{domain.FactHelp} }

// Facts は port.FactSource を満たす。バイナリが動けば、終了コードによらず「あった」とする。
func (s Source) Facts(ctx context.Context, target domain.FactTarget, keys []domain.FactKey) (domain.Facts, error) {
	if err := ctx.Err(); err != nil {
		return domain.Facts{}, err
	}
	if len(keys) == 0 {
		return domain.Facts{}, nil
	}
	path, err := s.locate(ctx, target)
	if err != nil {
		return domain.Facts{}, fmt.Errorf("help output: locate %s: %w", target.Component, err)
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return domain.Facts{}, &domain.UnknownError{
			Cause: domain.UnknownNotBuilt,
			Err:   fmt.Errorf("help output: %s is not built yet (%s): %w", target.Component, path, domain.ErrNotReady),
		}
	} else if err != nil {
		return domain.Facts{}, fmt.Errorf("help output: %w", err)
	}
	out, err := help.Run(ctx, path, nil)
	if err != nil {
		return domain.Facts{}, fmt.Errorf("help output: %s --help: %w", target.Component, err)
	}
	return factsOf(string(out.Stdout)+string(out.Stderr), keys), nil
}

// factsOf は、--help の答え output から、keys の事実を作る。FactHelpOutput のほかの名前の事実はないので、
// 「なかった」にする。
func factsOf(output string, keys []domain.FactKey) domain.Facts {
	var facts domain.Facts
	for _, k := range keys {
		_, subject := k.Split()
		switch {
		case k == domain.FactHelpOutput:
			facts.Set(k, output)
		case subject == "":
			facts.SetUnknown(k, "the fact has no subject")
		default:
			facts.SetAbsent(k)
		}
	}
	return facts
}
