package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 外から足す・置き換えることのできる定義の種類の登録（docs/decisions/0036-dynamic-capabilities.md の「外部注入」、#828）。
//
// 定義の表を持つパッケージは、definitions.Kind の値を返す関数 Kind を置く。cmd では、その表を使う実装の登録のファイルに、
// 種類の登録を1行足し、実装には、いまの定義を返す関数を渡す。
//
//	// register_sourcecatalog_builtin.go
//	var sourceDefinitions = registerDefinitions(sourcebuiltin.Kind())
//
//	current, err := sourceDefinitions.Current(env.Definitions)
//
// 登録した種類は、up --definitions のディレクトリの、種類の名前のディレクトリから読まれ、読んだファイル、置き換えた定義、
// エラーが報告に出る（definitionReport）。

// definitionKinds は、登録した種類の名前から、その種類の報告を作る関数へ。
var definitionKinds = map[domain.DefinitionKind]func(definitions.Set) (domain.DefinitionKindReport, error){}

// registerDefinitions は、定義の種類 k を登録し、k を返す。名前が重なったら、組み込みの間違いなので panic する。
func registerDefinitions[T any](k definitions.Kind[T]) definitions.Kind[T] {
	if _, dup := definitionKinds[k.Name]; dup {
		panic(fmt.Sprintf("definitions: kind %q is registered twice", k.Name))
	}
	definitionKinds[k.Name] = k.Report
	return k
}

// definitionReport は、ディレクトリの中身 s を、登録したすべての種類で重ねた結果を返す。
func definitionReport(s definitions.Set) (domain.DefinitionReport, error) {
	names := slices.Sorted(maps.Keys(definitionKinds))
	out := domain.DefinitionReport{Dir: s.Dir(), Unused: s.Unused(names)}
	for _, name := range names {
		r, err := definitionKinds[name](s)
		if err != nil {
			return domain.DefinitionReport{}, err
		}
		out.Kinds = append(out.Kinds, r)
	}
	return out, nil
}

// definitionLines は、報告を、人が読む文の並びにする。外の定義のない種類は出さない。
func definitionLines(report domain.DefinitionReport) (used, problems []string) {
	for _, r := range report.Kinds {
		for _, e := range r.Errors {
			problems = append(problems, "定義のエラー（"+string(r.Kind)+" はデフォルトの定義を使います）: "+e.Error())
		}
		if len(r.Errors) > 0 || len(r.Files) == 0 {
			continue
		}
		files := make([]string, len(r.Files))
		for i, f := range r.Files {
			files[i] = f.Path + " (sha256:" + f.SHA256[:12] + ")"
		}
		used = append(used, fmt.Sprintf("外の定義 %s: %s、置き換え: %s、追加: %s", r.Kind, strings.Join(files, ", "), orNone(r.Replaced), orNone(r.Added)))
	}
	for _, e := range report.Unused {
		problems = append(problems, "使わない定義: "+strings.TrimSpace(e.Error()))
	}
	return used, problems
}

func orNone(ids []string) string {
	if len(ids) == 0 {
		return "なし"
	}
	return strings.Join(ids, ", ")
}

// printDefinitions は、s の報告を out に1行ずつ書く。
func printDefinitions(out io.Writer, s definitions.Set) error {
	report, err := definitionReport(s)
	if err != nil {
		return err
	}
	used, problems := definitionLines(report)
	for _, l := range slices.Concat(used, problems) {
		fmt.Fprintln(out, l)
	}
	return nil
}

// logDefinitions は、s の報告をログに出す。
func logDefinitions(log *slog.Logger, s definitions.Set) error {
	report, err := definitionReport(s)
	if err != nil {
		return err
	}
	used, problems := definitionLines(report)
	for _, l := range used {
		log.Info(l)
	}
	for _, l := range problems {
		log.Warn(l)
	}
	return nil
}

// definitionsFlag は、外の定義のディレクトリの指定 -definitions を fs に足す。
func definitionsFlag(fs *flag.FlagSet, dir *string) {
	fs.StringVar(dir, "definitions", "", "デフォルトの定義に足す・置き換える定義を置いたディレクトリ（<種類>/*.yaml。種類: "+strings.Join(definitionKindNames(), "、")+"）")
}

func definitionKindNames() []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(definitionKinds)) {
		out = append(out, string(k))
	}
	return out
}

// rereadingCatalog は、コンポーネントの定義を1つ読むたびに、外の定義のディレクトリを読み直すカタログ。コンテナのエージェントで、
// コンポーネントを起動するたびに新しい定義を使うために使う（起動の操作を受けるのは、別のコンテナのバックエンド）。
type rereadingCatalog struct {
	port.ComponentCatalog
	store *definitions.Store
	// onProblem は、外の定義のエラー1つごとに呼ぶ。エラーのある種類はデフォルトの定義で起動するので、黙っていると気づけない。
	onProblem func(error)
}

func (c rereadingCatalog) Get(ctx context.Context, name domain.ComponentName) (domain.ComponentDefinition, error) {
	report, err := definitionReport(c.store.Reload())
	if err != nil {
		return domain.ComponentDefinition{}, err
	}
	_, problems := definitionLines(report)
	for _, p := range problems {
		c.onProblem(errors.New(p))
	}
	return c.ComponentCatalog.Get(ctx, name)
}

// rereadingCluster は、クラスタかコンポーネントを起動する操作の前に、外の定義のディレクトリを読み直し、報告をログに出す。
type rereadingCluster struct {
	httpapi.Cluster
	store *definitions.Store
	log   *slog.Logger
}

func (c rereadingCluster) reread() error { return logDefinitions(c.log, c.store.Reload()) }

func (c rereadingCluster) Start(ctx context.Context, spec domain.StartSpec) ([]domain.PreparedSource, error) {
	if err := c.reread(); err != nil {
		return nil, err
	}
	return c.Cluster.Start(ctx, spec)
}

func (c rereadingCluster) Rebuild(ctx context.Context, name domain.ComponentName, settings domain.Settings) (domain.Process, error) {
	if err := c.reread(); err != nil {
		return domain.Process{}, err
	}
	return c.Cluster.Rebuild(ctx, name, settings)
}

func (c rereadingCluster) RebuildEdited(ctx context.Context, name domain.ComponentName, settings domain.Settings, edit domain.EditVersionID) (domain.Process, error) {
	if err := c.reread(); err != nil {
		return domain.Process{}, err
	}
	return c.Cluster.RebuildEdited(ctx, name, settings, edit)
}

// rereadingRestarter は、自分で終わったコンポーネントを起動し直す前に、外の定義のディレクトリを読み直し、報告をログに出す
// （エージェントも起動のときに読み直すので、バックエンドの定義をそろえる）。
type rereadingRestarter struct {
	usecase.ComponentRestarter
	store *definitions.Store
	log   *slog.Logger
}

func (r rereadingRestarter) RestartFailed(ctx context.Context, name domain.ComponentName) (domain.Process, bool, error) {
	if err := logDefinitions(r.log, r.store.Reload()); err != nil {
		return domain.Process{}, false, err
	}
	return r.ComponentRestarter.RestartFailed(ctx, name)
}

// definitionControl は、画面から、いまの外の定義の報告を読み、ディレクトリを読み直す操作（httpapi.Definitions）。
type definitionControl struct {
	store *definitions.Store
	log   *slog.Logger
}

// Report は、最後に読んだディレクトリの報告を返す。
func (c definitionControl) Report() (domain.DefinitionReport, error) {
	return definitionReport(c.store.Set())
}

// Reload は、ディレクトリを読み直し、報告をログに出して返す。動いているコンポーネントには、次の起動から効く。
func (c definitionControl) Reload() (domain.DefinitionReport, error) {
	set := c.store.Reload()
	if err := logDefinitions(c.log, set); err != nil {
		return domain.DefinitionReport{}, err
	}
	return definitionReport(set)
}
