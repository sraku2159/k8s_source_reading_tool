package main

import (
	"flag"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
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
// 登録した種類は、up --definitions の置き場の、種類の名前のディレクトリから読まれ、読んだファイル、置き換えた定義、
// 誤りが報告に出る（definitionReport）。

// definitionKinds は、登録した種類の名前から、その種類の報告を作る関数へ。
var definitionKinds = map[domain.DefinitionKind]func(definitions.Set) (definitions.Report, error){}

// registerDefinitions は、定義の種類 k を登録し、k を返す。名前が重なったら、組み込みの間違いなので panic する。
func registerDefinitions[T any](k definitions.Kind[T]) definitions.Kind[T] {
	if _, dup := definitionKinds[k.Name]; dup {
		panic(fmt.Sprintf("definitions: kind %q is registered twice", k.Name))
	}
	definitionKinds[k.Name] = k.Report
	return k
}

// definitionReport は、置き場の中身 s を、登録したすべての種類で重ねた結果を、種類の名前の順に返す。unused は、どの
// 種類にも当たらないもの。
func definitionReport(s definitions.Set) (reports []definitions.Report, unused []domain.DefinitionError, err error) {
	names := slices.Sorted(maps.Keys(definitionKinds))
	for _, name := range names {
		r, err := definitionKinds[name](s)
		if err != nil {
			return nil, nil, err
		}
		reports = append(reports, r)
	}
	return reports, s.Unused(names), nil
}

// definitionLines は、報告を、人が読む文の並びにする。外の定義のない種類は出さない。
func definitionLines(reports []definitions.Report, unused []domain.DefinitionError) (used, problems []string) {
	for _, r := range reports {
		for _, e := range r.Errors {
			problems = append(problems, "定義の誤り（"+string(r.Kind)+" は同梱の定義を使います）: "+e.Error())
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
	for _, e := range unused {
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

// logDefinitions は、s の報告をログに出す。
func logDefinitions(log *slog.Logger, s definitions.Set) error {
	reports, unused, err := definitionReport(s)
	if err != nil {
		return err
	}
	used, problems := definitionLines(reports, unused)
	for _, l := range used {
		log.Info(l)
	}
	for _, l := range problems {
		log.Warn(l)
	}
	return nil
}

// definitionsFlag は、外の定義の置き場の指定 -definitions を fs に足す。
func definitionsFlag(fs *flag.FlagSet, dir *string) {
	fs.StringVar(dir, "definitions", "", "同梱の定義に足す・置き換える定義を置いたディレクトリ（<種類>/*.yaml。種類: "+strings.Join(definitionKindNames(), "、")+"）")
}

func definitionKindNames() []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(definitionKinds)) {
		out = append(out, string(k))
	}
	return out
}
