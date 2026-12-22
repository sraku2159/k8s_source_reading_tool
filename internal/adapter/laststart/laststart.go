// Package laststart は、最後の起動の内容（usecase.LastStart）を1つのファイルに残し、バックエンドを作り直したあと（up のあと
// など）にも読めるようにする（usecase.ClusterConfig.LastStarted と SaveLastStarted）。画面が、起動の入力に最後に起動した
// バージョンと渡し方を出すのに使う。
//
// 残すのは、起動の引数の渡し方、参照先のタグやコミットと、それを選んだ根拠だけ。ビルドの出力の場所は残さない（使えるかを
// 確かめずに使わないように）。取得元の URL も残さない（認証情報を書けるので）。
package laststart

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// version は、ファイルの形のバージョン。意味を変えるときに上げる。
const version = 1

// File は、残す先のファイルのパス。親のディレクトリは作っておく。
type File string

// record は、ファイルの中身。このパッケージの中だけで読み書きし、ほかの言語の実装と共有する約束ではない。
type record struct {
	Version    int         `json:"version"`
	Launch     string      `json:"launch"`
	Components []component `json:"components"`
}

type component struct {
	Name       string      `json:"name"`
	Source     string      `json:"source"`
	Rule       string      `json:"rule"`
	Spec       spec        `json:"spec"`
	Commit     string      `json:"commit"`
	Dependency *dependency `json:"dependency,omitempty"`
}

type spec struct {
	Ref         string `json:"ref,omitempty"`
	WorkingTree bool   `json:"workingTree,omitempty"`
}

type dependency struct {
	From       string `json:"from"`
	FromCommit string `json:"fromCommit"`
	Expected   spec   `json:"expected"`
}

// Save は、last を、前の中身と置き換えて残す。
func (f File) Save(last usecase.LastStart) error {
	data, err := encode(last)
	if err != nil {
		return fmt.Errorf("last start: %w", err)
	}
	if err := atomicfile.Write(string(f), data); err != nil {
		return fmt.Errorf("last start: %w", err)
	}
	return nil
}

// Load は、残したものを返す。まだなければゼロ値を返す。読めない形なら誤りを返す。
func (f File) Load() (usecase.LastStart, error) {
	data, err := os.ReadFile(string(f))
	if errors.Is(err, fs.ErrNotExist) {
		return usecase.LastStart{}, nil
	}
	if err != nil {
		return usecase.LastStart{}, fmt.Errorf("last start: %w", err)
	}
	last, err := decode(data)
	if err != nil {
		return usecase.LastStart{}, fmt.Errorf("last start: %s: %w", f, err)
	}
	return last, nil
}

func encode(last usecase.LastStart) ([]byte, error) {
	out := record{Version: version, Launch: string(last.Launch), Components: make([]component, 0, len(last.Sources))}
	for _, s := range last.Sources {
		c := component{
			Name:   string(s.Component),
			Source: string(s.Source.Name),
			Rule:   string(s.Source.Rule),
			Spec:   specOf(s.Source.Build.Resolved.Spec),
			Commit: s.Source.Build.Resolved.Commit,
		}
		if d := s.Source.Dependency; d != nil {
			c.Dependency = &dependency{From: string(d.From), FromCommit: d.FromCommit, Expected: specOf(d.Expected)}
		}
		out.Components = append(out.Components, c)
	}
	return json.MarshalIndent(out, "", "  ")
}

func decode(data []byte) (usecase.LastStart, error) {
	var in record
	if err := json.Unmarshal(data, &in); err != nil {
		return usecase.LastStart{}, err
	}
	if in.Version != version {
		return usecase.LastStart{}, fmt.Errorf("version %d is not supported (want %d)", in.Version, version)
	}
	out := usecase.LastStart{Launch: domain.LaunchMode(in.Launch), Sources: make([]usecase.ComponentSource, 0, len(in.Components))}
	for _, c := range in.Components {
		s := domain.PreparedSource{
			Name:  domain.SourceName(c.Source),
			Rule:  domain.SourceRule(c.Rule),
			Build: domain.BuildSource{Resolved: domain.ResolvedSource{Spec: c.Spec.domain(), Commit: c.Commit}},
		}
		if d := c.Dependency; d != nil {
			s.Dependency = &domain.DependencyEvidence{From: domain.SourceName(d.From), FromCommit: d.FromCommit, Expected: d.Expected.domain()}
		}
		out.Sources = append(out.Sources, usecase.ComponentSource{Component: domain.ComponentName(c.Name), Source: s})
	}
	return out, nil
}

func specOf(s domain.SourceSpec) spec {
	return spec{Ref: s.Ref, WorkingTree: s.WorkingTree}
}

func (s spec) domain() domain.SourceSpec {
	return domain.SourceSpec{Ref: s.Ref, WorkingTree: s.WorkingTree}
}
