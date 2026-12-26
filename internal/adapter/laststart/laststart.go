// Package laststart は、最後の起動と、そのあとのビルドし直しの内容（usecase.LastStart）を1つのファイルに残し、バックエンドを
// 起動し直したあとにも読めるようにする（usecase.ClusterConfig.LastStarted と SaveLastStarted）。起動の入力に最後に起動した
// バージョンと渡し方を出すのと、動き続けているコンポーネントのソース、設定値、プロセスを読み戻す（usecase.Cluster.Restore）のに使う。
//
// 残すのは、それを決めるのに要るものだけ。最後のビルドは、同じビルドかを見分ける ID と時刻だけを残す。取り出したソースとビルドの出力の場所は残さず、読み戻すときに参照先から決め直す（使えるかを
// 確かめずに使わないように）。認証情報を含む取得元の URL は残さない。
//
// ファイルは置き換えの形で書く（atomicfile）ので、書いている途中で落ちても、前の内容のまま残る。
package laststart

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// version は、ファイルの形のバージョン。意味を変えるときに上げる。項目を足すだけなら、前のバックエンドも読めるので上げない。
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
	RemoteURL  string      `json:"remoteUrl,omitempty"`
	WorkTree   string      `json:"workTree,omitempty"`
	Dirty      bool        `json:"dirty,omitempty"`
	Dependency *dependency `json:"dependency,omitempty"`
	// Started は、#993 より前のバックエンドが書いたファイルにはない。
	Started *started `json:"started,omitempty"`
}

// started は、最後のビルドと、起動したプロセス。
type started struct {
	Edit         string            `json:"edit,omitempty"`
	Flags        map[string]string `json:"flags,omitempty"`
	FeatureGates map[string]bool   `json:"featureGates,omitempty"`
	Process      *process          `json:"process,omitempty"`
	// Build は、作業ツリーのビルドと、この項目を足す前のバックエンドが書いたファイルにはない。
	Build *build `json:"build,omitempty"`
}

// build は、成功したビルドの計画の ID（中身のハッシュ）と、終えた時刻。
type build struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
}

type process struct {
	PID    int    `json:"pid"`
	Binary string `json:"binary"`
}

type spec struct {
	// Location は、認証情報を含むか、#993 より前のバックエンドが書いたファイルなら空。
	Location    string `json:"location,omitempty"`
	Ref         string `json:"ref,omitempty"`
	WorkingTree bool   `json:"workingTree,omitempty"`
}

type dependency struct {
	From       string `json:"from"`
	FromCommit string `json:"fromCommit"`
	Expected   spec   `json:"expected"`
	// 下は、#993 より前のバックエンドが書いたファイルにはない。
	Name           string `json:"name,omitempty"`
	Version        string `json:"version,omitempty"`
	File           string `json:"file,omitempty"`
	Line           int    `json:"line,omitempty"`
	ExpectedCommit string `json:"expectedCommit,omitempty"`
	Differs        bool   `json:"differs,omitempty"`
	CheckError     string `json:"checkError,omitempty"`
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

// Load は、残したものを返す。まだなければゼロ値を返す。読めない形ならエラーを返す。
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
		src := s.Source.Build.Resolved
		c := component{
			Name:       string(s.Component),
			Source:     string(s.Source.Name),
			Rule:       string(s.Source.Rule),
			Spec:       specOf(src.Spec),
			Commit:     src.Commit,
			RemoteURL:  src.RemoteURL,
			WorkTree:   src.WorkTree,
			Dirty:      src.Dirty,
			Dependency: dependencyOf(s.Source.Dependency),
		}
		if v, ok := last.Components[s.Component]; ok {
			c.Started = startedOf(s.Source.Build.Edit, v)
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
	out := usecase.LastStart{
		Launch:     domain.LaunchMode(in.Launch),
		Sources:    make([]usecase.ComponentSource, 0, len(in.Components)),
		Components: map[domain.ComponentName]usecase.StartedComponent{},
	}
	for _, c := range in.Components {
		name := domain.ComponentName(c.Name)
		s := domain.PreparedSource{
			Name: domain.SourceName(c.Source),
			Rule: domain.SourceRule(c.Rule),
			Build: domain.BuildSource{Resolved: domain.ResolvedSource{
				Spec: c.Spec.domain(), Commit: c.Commit, RemoteURL: c.RemoteURL, WorkTree: c.WorkTree, Dirty: c.Dirty,
			}},
			Dependency: c.Dependency.domain(),
		}
		if c.Started != nil {
			s.Build.Edit = domain.EditVersionID(c.Started.Edit)
			out.Components[name] = c.Started.domain(name)
		}
		out.Sources = append(out.Sources, usecase.ComponentSource{Component: name, Source: s})
	}
	return out, nil
}

func startedOf(edit domain.EditVersionID, v usecase.StartedComponent) *started {
	out := &started{Edit: string(edit), Flags: v.Settings.Flags, FeatureGates: v.Settings.FeatureGates}
	if p := v.Process; p != (domain.Process{}) {
		out.Process = &process{PID: p.PID, Binary: p.BinaryPath}
	}
	if b := v.Build; b.ID != "" && !b.At.IsZero() {
		out.Build = &build{ID: string(b.ID), At: b.At}
	}
	return out
}

func (s *started) domain(name domain.ComponentName) usecase.StartedComponent {
	out := usecase.StartedComponent{Settings: domain.Settings{Flags: s.Flags, FeatureGates: s.FeatureGates}}
	if p := s.Process; p != nil {
		out.Process = domain.Process{Component: name, PID: p.PID, BinaryPath: p.Binary}
	}
	if b := s.Build; b != nil {
		out.Build = usecase.RecordedBuild{ID: domain.BuildID(b.ID), At: b.At}
	}
	return out
}

func dependencyOf(d *domain.DependencyEvidence) *dependency {
	if d == nil {
		return nil
	}
	return &dependency{
		From: string(d.From), FromCommit: d.FromCommit, Expected: specOf(d.Expected),
		Name: d.Version.Name, Version: d.Version.Version, File: d.Version.File, Line: d.Version.Line,
		ExpectedCommit: d.ExpectedCommit, Differs: d.Differs, CheckError: gitrepo.MaskURLs(d.CheckError),
	}
}

func (d *dependency) domain() *domain.DependencyEvidence {
	if d == nil {
		return nil
	}
	return &domain.DependencyEvidence{
		From: domain.SourceName(d.From), FromCommit: d.FromCommit, Expected: d.Expected.domain(),
		Version:        domain.DependencyVersion{Name: d.Name, Version: d.Version, File: d.File, Line: d.Line},
		ExpectedCommit: d.ExpectedCommit, Differs: d.Differs, CheckError: d.CheckError,
	}
}

// specOf は、認証情報を含む場所を除いた s を返す。
func specOf(s domain.SourceSpec) spec {
	out := spec{Location: s.Location, Ref: s.Ref, WorkingTree: s.WorkingTree}
	if gitrepo.MaskURLs(s.Location) != s.Location {
		out.Location = ""
	}
	return out
}

func (s spec) domain() domain.SourceSpec {
	return domain.SourceSpec{Location: s.Location, Ref: s.Ref, WorkingTree: s.WorkingTree}
}
