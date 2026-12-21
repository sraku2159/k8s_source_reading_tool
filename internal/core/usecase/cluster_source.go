package usecase

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// このファイルは、Cluster がコンポーネントをビルドする前にソースを用意する手順（参照先の決定、依存の情報との比較、
// 解決、取り出し、Go の版）をまとめる。

// prepareSources は、ソースを依存元が先になる順に用意する（参照先の決定、解決、取り出し、Go の版）。
// 名前で引けるものと、その順に並べたものを返す。
func (c *Cluster) prepareSources(ctx context.Context, sources []domain.SourceDefinition, pins map[domain.SourceName]domain.SourceSpec) (map[domain.SourceName]domain.PreparedSource, []domain.PreparedSource, error) {
	names, err := domain.SourceOrder(sources)
	if err != nil {
		return nil, nil, fmt.Errorf("component catalog: %w", err)
	}
	byName := make(map[domain.SourceName]domain.SourceDefinition, len(sources))
	for _, s := range sources {
		byName[s.Name] = s
	}
	for name := range pins {
		if _, ok := byName[name]; !ok {
			return nil, nil, fmt.Errorf("reference for source %q: %w", name, domain.ErrNotFound)
		}
	}
	out := make(map[domain.SourceName]domain.PreparedSource, len(names))
	list := make([]domain.PreparedSource, 0, len(names))
	for _, name := range names {
		ps, err := c.prepareSource(ctx, byName[name], pins, out)
		if err != nil {
			return nil, nil, err
		}
		out[name] = ps
		list = append(list, ps)
	}
	return out, list, nil
}

// prepareSource は、ソースを1つ用意する。依存元は prepared にすでにある。
func (c *Cluster) prepareSource(ctx context.Context, def domain.SourceDefinition, pins map[domain.SourceName]domain.SourceSpec, prepared map[domain.SourceName]domain.PreparedSource) (domain.PreparedSource, error) {
	spec, pinned := pins[def.Name]
	rule := domain.SourcePinned
	switch {
	case pinned:
		spec = withDefaultLocation(spec, def.Default)
		if spec.Location == "" {
			return domain.PreparedSource{}, fmt.Errorf("source %q has no location: specify one: %w", def.Name, domain.ErrInvalidArgument)
		}
	case def.Follow != nil:
		rule = domain.SourceFollowed
	case def.Default.Location != "":
		spec = def.Default
	default:
		return domain.PreparedSource{}, fmt.Errorf("source %q has no reference: specify one: %w", def.Name, domain.ErrInvalidArgument)
	}

	var followed *domain.DependencyEvidence
	if f := def.Follow; f != nil && rule == domain.SourceFollowed {
		from := prepared[f.From]
		followed = &domain.DependencyEvidence{From: f.From, FromCommit: from.Build.Resolved.Commit}
		target := fmt.Sprintf("%s: %s of %s", def.Name, f.Name, f.From)
		v, err := stepValue(ctx, c, StepReadDependency, target, func() (domain.DependencyVersion, error) {
			return c.readDependency(ctx, *f, from.Build.Dir)
		})
		if err != nil {
			return domain.PreparedSource{}, err
		}
		followed.Version, followed.Expected = v, f.Spec(v.Version)
		spec = followed.Expected
	}

	src, err := c.prepare(ctx, def.Name, spec)
	if err != nil {
		return domain.PreparedSource{}, err
	}
	ps := domain.PreparedSource{Name: def.Name, Rule: rule, Build: src, Dependency: followed}
	if followed != nil {
		followed.ExpectedCommit = src.Resolved.Commit
	} else if f := def.Follow; f != nil {
		ps.Dependency = c.compareWithDependency(ctx, *f, prepared[f.From], src)
	}
	return ps, nil
}

// withDefaultLocation は、場所のない指定 spec に、定義のデフォルト def の場所を補う。作業ツリーの指定は、
// 手元のパスを必ず書くものなので補わない。場所のある指定はそのまま返す。
func withDefaultLocation(spec, def domain.SourceSpec) domain.SourceSpec {
	if spec.Location != "" || spec.WorkingTree {
		return spec
	}
	spec.Location = def.Location
	return spec
}

// compareWithDependency は、指定した参照先でビルドするソース src を、依存の規則 f に従ったときの参照先と比べる。
// 依存の情報は比べるためだけに読むので、読めなかったときや、従ったときの参照先を解決できなかったときも、
// 失敗にはせず、理由を CheckError に書いて返す。そのとき Differs は false にする。
func (c *Cluster) compareWithDependency(ctx context.Context, f domain.DependencyRule, from domain.PreparedSource, src domain.BuildSource) *domain.DependencyEvidence {
	e := &domain.DependencyEvidence{From: f.From, FromCommit: from.Build.Resolved.Commit}
	v, err := c.readDependency(ctx, f, from.Build.Dir)
	if err != nil {
		e.CheckError = err.Error()
		return e
	}
	e.Version, e.Expected = v, f.Spec(v.Version)
	expected, err := c.fetcher.Resolve(ctx, e.Expected)
	if err != nil {
		e.CheckError = fmt.Sprintf("resolve %s: %v", describeSpec(e.Expected), err)
		return e
	}
	e.ExpectedCommit = expected.Commit
	e.Differs = expected.Commit != src.Resolved.Commit
	return e
}

// readDependency は、依存元のソースコード dir から、規則 f の名前の版を読む。
func (c *Cluster) readDependency(ctx context.Context, f domain.DependencyRule, dir string) (domain.DependencyVersion, error) {
	r, ok := c.readers[f.Reader]
	if !ok {
		return domain.DependencyVersion{}, fmt.Errorf("dependency reader %q: %w", f.Reader, domain.ErrNotFound)
	}
	return r.Read(ctx, dir, f.Name)
}

// prepare は、ソース name の参照先 spec を解決し、ビルドに使うディレクトリと Go の版を決める。作業ツリーでなければ、
// ソースとコミットごとのディレクトリに取り出す（取り出し済みでも Fetch し直す。SourceFetcher.Fetch は、
// 前に同じコミットを取り出したディレクトリの中身をそのコミットにそろえる）。
func (c *Cluster) prepare(ctx context.Context, name domain.SourceName, spec domain.SourceSpec) (domain.BuildSource, error) {
	resolved, err := stepValue(ctx, c, StepResolveSource, string(name)+": "+describeSpec(spec), func() (domain.ResolvedSource, error) {
		return c.fetcher.Resolve(ctx, spec)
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
		if dir, err = c.sourceDir(name, resolved.Commit); err != nil {
			return domain.BuildSource{}, err
		}
		if err := c.step(ctx, StepFetchSource, string(name)+": "+resolved.Commit, func() error {
			return c.fetcher.Fetch(ctx, resolved, dir)
		}); err != nil {
			return domain.BuildSource{}, err
		}
	}
	goVersion, err := stepValue(ctx, c, StepGoVersion, dir, func() (string, error) {
		return readGoVersion(c.readFile, dir)
	})
	if err != nil {
		return domain.BuildSource{}, err
	}
	return domain.BuildSource{Resolved: resolved, Dir: dir, GoVersion: goVersion}, nil
}

func describeSpec(spec domain.SourceSpec) string {
	if spec.WorkingTree {
		return spec.Location + " (working tree)"
	}
	return spec.Location + "@" + spec.Ref
}

// readGoVersion は、dir の .go-version と go.mod を readFile で読み、ビルドに使う Go の版を決める
// （domain.ParseGoVersion）。ないファイルは空として扱う。
func readGoVersion(readFile func(string) ([]byte, error), dir string) (string, error) {
	read := func(name string) ([]byte, error) {
		b, err := readFile(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return b, err
	}
	goVersionFile, err := read(".go-version")
	if err != nil {
		return "", err
	}
	goMod, err := read("go.mod")
	if err != nil {
		return "", err
	}
	return domain.ParseGoVersion(goVersionFile, goMod)
}

// sourceDir は、ソース name のコミットのファイルを取り出すディレクトリを返す。名前かコミットが1つのディレクトリの
// 名前にならないとき（空、区切りを含む、. や ..）は、WorkDir の外を指さないよう error を返す。
func (c *Cluster) sourceDir(name domain.SourceName, commit string) (string, error) {
	for _, part := range []string{string(name), commit} {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) || strings.ContainsRune(part, 0) {
			return "", fmt.Errorf("source %q at commit %q cannot be a directory name", name, commit)
		}
	}
	return filepath.Join(c.workDir, "source", string(name), commit), nil
}
