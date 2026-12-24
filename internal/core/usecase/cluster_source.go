package usecase

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// sourcePreparer は、コンポーネントをビルドする前にソースを用意する（参照先の決定、依存の情報との比較、解決、取り出し、Go の
// バージョン）。用意したものは覚えず、preparedSources で返す。
type sourcePreparer struct {
	fetcher port.SourceFetcher
	// readers は、依存の情報の読み方を名前（domain.DependencyRule.Reader）で引くもの。
	readers    map[string]port.DependencyReader
	goVersions func() domain.GoVersionRules
	readFile   func(name string) ([]byte, error)
	// workDir は、参照先のファイルを取り出すディレクトリの親（sourceDir）。
	workDir string
	// report は、手順の進み具合を配信する。
	report progressReporter
}

// preparedSources は、Start で用意したソース。作ったあとは書き換えない（変えるときは with で新しい値を作る）。
type preparedSources struct {
	// sources は、クラスタ全体の参照先で用意したソース。
	sources map[domain.SourceName]domain.PreparedSource
	// components は、コンポーネントごとの指定（domain.SourcePins.Components）で用意したソース。指定のないコンポーネントは
	// 入れない。
	components map[domain.ComponentName]domain.PreparedSource
}

// of は、コンポーネント def のビルドに使うソースを返す。用意していなければ false。
func (p preparedSources) of(def domain.ComponentDefinition) (domain.PreparedSource, bool) {
	if ps, ok := p.components[def.Name]; ok {
		return ps, true
	}
	ps, ok := p.sources[def.Source]
	return ps, ok
}

// with は、コンポーネント def のビルドに使うソースを ps に替えたものを返す。コンポーネントごとに指定していなければ、
// 同じソースを使うほかのコンポーネントのものも替わる。
func (p preparedSources) with(def domain.ComponentDefinition, ps domain.PreparedSource) preparedSources {
	if _, ok := p.components[def.Name]; ok {
		p.components = maps.Clone(p.components)
		p.components[def.Name] = ps
		return p
	}
	p.sources = maps.Clone(p.sources)
	p.sources[def.Source] = ps
	return p
}

// adding は、コンポーネント def のビルドに使うソースとして ps を足したものを返す。コンポーネントごとに指定したものかは、ps の Rule で
// 決める。
func (p preparedSources) adding(def domain.ComponentDefinition, ps domain.PreparedSource) preparedSources {
	out := preparedSources{sources: maps.Clone(p.sources), components: maps.Clone(p.components)}
	if ps.Rule == domain.SourceComponentPinned {
		if out.components == nil {
			out.components = map[domain.ComponentName]domain.PreparedSource{}
		}
		out.components[def.Name] = ps
		return out
	}
	if out.sources == nil {
		out.sources = map[domain.SourceName]domain.PreparedSource{}
	}
	out.sources[ps.Name] = ps
	return out
}

// prepareSources は、ソースを依存元が先になる順に用意し（参照先の決定、解決、取り出し、Go のバージョン）、そのあとで、
// コンポーネントごとに指定したソースを order の順に用意する。用意したものと、クラスタ全体の参照先で用意したソースを
// 用意した順に並べたものを返す。同じソースの同じ指定は1回だけ解決して取り出す。
func (p sourcePreparer) prepareSources(ctx context.Context, order []domain.ComponentName, defs map[domain.ComponentName]domain.ComponentDefinition, sources []domain.SourceDefinition, pins domain.SourcePins) (preparedSources, []domain.PreparedSource, error) {
	fail := func(err error) (preparedSources, []domain.PreparedSource, error) { return preparedSources{}, nil, err }
	names, err := domain.SourceOrder(sources)
	if err != nil {
		return fail(fmt.Errorf("component catalog: %w", err))
	}
	byName := make(map[domain.SourceName]domain.SourceDefinition, len(sources))
	for _, s := range sources {
		byName[s.Name] = s
	}
	if err := checkPins(pins, slices.Collect(maps.Values(defs)), sources); err != nil {
		return fail(err)
	}
	prepare := p.prepareOnce()
	out := preparedSources{
		sources:    make(map[domain.SourceName]domain.PreparedSource, len(names)),
		components: make(map[domain.ComponentName]domain.PreparedSource, len(pins.Components)),
	}
	list := make([]domain.PreparedSource, 0, len(names))
	for _, name := range names {
		if overridden(byName[name], sources, defs, pins.Components) {
			continue
		}
		ps, err := p.prepareSource(ctx, prepare, byName[name], pins.Sources, out.sources)
		if err != nil {
			return fail(err)
		}
		out.sources[name] = ps
		list = append(list, ps)
	}
	for _, name := range order {
		spec, ok := pins.Components[name]
		if !ok {
			continue
		}
		ps, err := p.preparePinned(ctx, prepare, byName[defs[name].Source], spec, domain.SourceComponentPinned, out.sources)
		if err != nil {
			return fail(fmt.Errorf("reference for component %q: %w", name, err))
		}
		out.components[name] = ps
	}
	return out, list, nil
}

// overridden は、ソース def を使うコンポーネントがあって、そのすべてが pins でコンポーネントごとに指定され、sources の
// ほかのソースの依存元でもないことを返す。そのソースは、クラスタ全体の参照先では何にも使わないので用意しない。
func overridden(def domain.SourceDefinition, sources []domain.SourceDefinition, defs map[domain.ComponentName]domain.ComponentDefinition, pins map[domain.ComponentName]domain.SourceSpec) bool {
	if slices.ContainsFunc(sources, func(s domain.SourceDefinition) bool { return s.Follow != nil && s.Follow.From == def.Name }) {
		return false
	}
	used := false
	for name, d := range defs {
		if d.Source != def.Name {
			continue
		}
		if _, ok := pins[name]; !ok {
			return false
		}
		used = true
	}
	return used
}

// prepareFunc は、ソースの参照先を解決し、ビルドに使えるようにする（sourcePreparer.prepare）。
type prepareFunc func(context.Context, domain.SourceName, domain.SourceSpec) (domain.BuildSource, error)

// prepareOnce は、sourcePreparer.prepare と同じ結果を返し、同じソースの同じ指定には前の結果を返す関数を作る。複数の
// コンポーネントに同じブランチを指定したとき、解決し直してコミットがずれることも防ぐ。
func (p sourcePreparer) prepareOnce() prepareFunc {
	type key struct {
		name domain.SourceName
		spec domain.SourceSpec
	}
	done := map[key]domain.BuildSource{}
	return func(ctx context.Context, name domain.SourceName, spec domain.SourceSpec) (domain.BuildSource, error) {
		k := key{name, spec}
		if src, ok := done[k]; ok {
			return src, nil
		}
		src, err := p.prepare(ctx, name, spec)
		if err != nil {
			return domain.BuildSource{}, err
		}
		done[k] = src
		return src, nil
	}
}

// prepareSource は、ソースを1つ、クラスタ全体の参照先（pins の指定か、定義のデフォルト）で用意する。依存元は prepared に
// すでにある。
func (p sourcePreparer) prepareSource(ctx context.Context, prepare prepareFunc, def domain.SourceDefinition, pins map[domain.SourceName]domain.SourceSpec, prepared map[domain.SourceName]domain.PreparedSource) (domain.PreparedSource, error) {
	if spec, ok := pins[def.Name]; ok {
		return p.preparePinned(ctx, prepare, def, spec, domain.SourcePinned, prepared)
	}
	if def.Follow != nil {
		return p.prepareFollowed(ctx, prepare, def.Name, *def.Follow, prepared[def.Follow.From])
	}
	if def.Default.Location == "" {
		return domain.PreparedSource{}, fmt.Errorf("source %q has no reference: specify one: %w", def.Name, domain.ErrInvalidArgument)
	}
	return p.preparePinned(ctx, prepare, def, def.Default, domain.SourcePinned, prepared)
}

// preparePinned は、ソース def を、指定した参照先 spec で用意する。rule は指定のしかた。def に依存の規則があれば、
// 依存に従ったときの参照先と比べた結果を持たせる。
func (p sourcePreparer) preparePinned(ctx context.Context, prepare prepareFunc, def domain.SourceDefinition, spec domain.SourceSpec, rule domain.SourceRule, prepared map[domain.SourceName]domain.PreparedSource) (domain.PreparedSource, error) {
	spec = withDefaultLocation(spec, def)
	if spec.Location == "" {
		return domain.PreparedSource{}, fmt.Errorf("source %q has no location: specify one: %w", def.Name, domain.ErrInvalidArgument)
	}
	src, err := prepare(ctx, def.Name, spec)
	if err != nil {
		return domain.PreparedSource{}, err
	}
	ps := domain.PreparedSource{Name: def.Name, Rule: rule, Build: src}
	if f := def.Follow; f != nil {
		ps.Dependency = p.compareWithDependency(ctx, *f, prepared[f.From], src)
	}
	return ps, nil
}

// prepareFollowed は、ソース name を、依存元 from の依存の情報を規則 f で読んだ参照先で用意する。
func (p sourcePreparer) prepareFollowed(ctx context.Context, prepare prepareFunc, name domain.SourceName, f domain.DependencyRule, from domain.PreparedSource) (domain.PreparedSource, error) {
	target := fmt.Sprintf("%s: %s of %s", name, f.Name, f.From)
	v, err := stepValue(ctx, p.report, StepReadDependency, target, func() (domain.DependencyVersion, error) {
		return p.readDependency(ctx, f, from.Build.Dir)
	})
	if err != nil {
		return domain.PreparedSource{}, err
	}
	expected := f.Spec(v.Version)
	src, err := prepare(ctx, name, expected)
	if err != nil {
		return domain.PreparedSource{}, err
	}
	return domain.PreparedSource{Name: name, Rule: domain.SourceFollowed, Build: src, Dependency: &domain.DependencyEvidence{
		From:           f.From,
		FromCommit:     from.Build.Resolved.Commit,
		Version:        v,
		Expected:       expected,
		ExpectedCommit: src.Resolved.Commit,
	}}, nil
}

// withDefaultLocation は、場所のない指定 spec に、定義 def のデフォルトの場所か、依存の規則の場所を補う（ValidateSources
// により、両方を持つ定義はない）。作業ツリーの指定は、手元のパスを必ず書くものなので補わない。場所のある指定はそのまま返す。
func withDefaultLocation(spec domain.SourceSpec, def domain.SourceDefinition) domain.SourceSpec {
	if spec.Location != "" || spec.WorkingTree {
		return spec
	}
	spec.Location = def.Default.Location
	if spec.Location == "" && def.Follow != nil {
		spec.Location = def.Follow.Location
	}
	return spec
}

// compareWithDependency は、指定した参照先でビルドするソース src を、依存の規則 f に従ったときの参照先と比べる。
// 依存の情報は比べるためだけに読むので、読めなかったときや、従ったときの参照先を解決できなかったときも、
// 失敗にはせず、理由を CheckError に書いて返す。そのとき Differs は false にする。
func (p sourcePreparer) compareWithDependency(ctx context.Context, f domain.DependencyRule, from domain.PreparedSource, src domain.BuildSource) *domain.DependencyEvidence {
	e := &domain.DependencyEvidence{From: f.From, FromCommit: from.Build.Resolved.Commit}
	v, err := p.readDependency(ctx, f, from.Build.Dir)
	if err != nil {
		e.CheckError = err.Error()
		return e
	}
	e.Version, e.Expected = v, f.Spec(v.Version)
	expected, err := p.fetcher.Resolve(ctx, e.Expected)
	if err != nil {
		e.CheckError = fmt.Sprintf("resolve %s: %v", describeSpec(e.Expected), err)
		return e
	}
	e.ExpectedCommit = expected.Commit
	e.Differs = expected.Commit != src.Resolved.Commit
	return e
}

// readDependency は、依存元のソースコード dir から、規則 f の名前のバージョンを読む。
func (p sourcePreparer) readDependency(ctx context.Context, f domain.DependencyRule, dir string) (domain.DependencyVersion, error) {
	r, ok := p.readers[f.Reader]
	if !ok {
		return domain.DependencyVersion{}, fmt.Errorf("dependency reader %q: %w", f.Reader, domain.ErrNotFound)
	}
	return r.Read(ctx, dir, f.Name)
}

// prepare は、ソース name の参照先 spec を解決し、ビルドに使うディレクトリと Go のバージョンを決める。作業ツリーでなければ、
// ソースとコミットごとのディレクトリに取り出す（取り出し済みでも Fetch し直す。SourceFetcher.Fetch は、
// 前に同じコミットを取り出したディレクトリの中身をそのコミットにそろえる）。
func (p sourcePreparer) prepare(ctx context.Context, name domain.SourceName, spec domain.SourceSpec) (domain.BuildSource, error) {
	resolved, err := stepValue(ctx, p.report, StepResolveSource, string(name)+": "+describeSpec(spec), func() (domain.ResolvedSource, error) {
		return p.fetcher.Resolve(ctx, spec)
	})
	if err != nil {
		return domain.BuildSource{}, err
	}
	var dir string
	if resolved.WorkTree != "" {
		if !filepath.IsAbs(resolved.WorkTree) {
			return domain.BuildSource{}, fmt.Errorf("source repository resolved a working tree with a relative path %q", resolved.WorkTree)
		}
		dir = filepath.Clean(resolved.WorkTree)
	} else {
		if dir, err = sourceDir(p.workDir, name, resolved.Commit); err != nil {
			return domain.BuildSource{}, err
		}
		if err := p.report.step(ctx, StepFetchSource, string(name)+": "+resolved.Commit, func() error {
			return p.fetcher.Fetch(ctx, resolved, dir)
		}); err != nil {
			return domain.BuildSource{}, err
		}
	}
	goChoice, err := stepValue(ctx, p.report, StepGoVersion, dir, func() (domain.GoChoice, error) {
		return readGoVersion(p.goVersions(), p.readFile, dir)
	})
	if err != nil {
		return domain.BuildSource{}, err
	}
	return domain.BuildSource{Resolved: resolved, Dir: dir, GoVersion: goChoice.Version}, nil
}

func describeSpec(spec domain.SourceSpec) string {
	if spec.WorkingTree {
		return spec.Location + " (working tree)"
	}
	return spec.Location + "@" + spec.Ref
}

// readGoVersion は、dir のファイルを readFile で読み、ビルドに使う Go のバージョンを rules で決める。
func readGoVersion(rules domain.GoVersionRules, readFile func(string) ([]byte, error), dir string) (domain.GoChoice, error) {
	return rules.Read(func(name string) ([]byte, error) {
		return readFile(filepath.Join(dir, filepath.FromSlash(name)))
	})
}

// sourceDir は、ソース name のコミットのファイルを取り出すディレクトリを返す。名前かコミットが1つのディレクトリの
// 名前にならないとき（空、区切りを含む、. や ..）は、workDir の外を指さないよう error を返す。
func sourceDir(workDir string, name domain.SourceName, commit string) (string, error) {
	for _, part := range []string{string(name), commit} {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) || strings.ContainsRune(part, 0) {
			return "", fmt.Errorf("source %q at commit %q cannot be a directory name", name, commit)
		}
	}
	return filepath.Join(workDir, "source", string(name), commit), nil
}

// PreparedAt は、component のソースを参照先 src で用意したときのもの（ソースの名前と、ファイルを取り出すディレクトリ）を返す。
// 取り出しはしないので、ディレクトリはないことがある。書き換えたバージョンと Go のバージョンは入れない。
func (c *Cluster) PreparedAt(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) (domain.PreparedSource, error) {
	defs, err := c.catalog.List(ctx)
	if err != nil {
		return domain.PreparedSource{}, fmt.Errorf("list components: %w", err)
	}
	i := slices.IndexFunc(defs, func(d domain.ComponentDefinition) bool { return d.Name == component })
	if i < 0 {
		return domain.PreparedSource{}, fmt.Errorf("component %q: %w", component, domain.ErrNotFound)
	}
	name, dir := defs[i].Source, src.WorkTree
	if dir == "" {
		if dir, err = sourceDir(c.workDir, name, src.Commit); err != nil {
			return domain.PreparedSource{}, err
		}
	}
	return domain.PreparedSource{Name: name, Build: domain.BuildSource{Resolved: src, Dir: dir}}, nil
}
