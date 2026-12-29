package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	etcdbuilder "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/etcd"
	kubebuilder "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/kubernetes"
	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// writeDefinitions は、files（ディレクトリからの相対パスから中身へ）を置いた、外の定義のディレクトリを作る。
func writeDefinitions(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const (
	oldKubernetesYAML = `sources:
  - name: kubernetes
    default: {location: https://github.com/kubernetes/kubernetes, ref: v1.30.0}
`
	secondSourceYAML = `sources:
  - name: kubernetes-old
    default: {location: https://github.com/kubernetes/kubernetes, ref: v1.29.0}
`
	schedulerYAML = `components:
  - name: kube-scheduler
    source: kubernetes-old
    builder: kubernetes
    buildTarget: cmd/kube-scheduler
    args: ["--kubeconfig={{certs}}/kube-scheduler.kubeconfig", "--v=4"]
    dependsOn: [kube-apiserver]
    readyUrl: https://127.0.0.1:10259/healthz
`
	delveYAML = `versions:
  - version: v1.26.3
    conditions: [{fact: "go:version", op: go-at-least, value: "1.26"}]
    listen: unix
`
	kubernetesBuildYAML = `debugVariants: [{id: a, vars: ["DBG=1", "GOGCFLAGS=-trimpath="]}]
overlays: [{id: a, mode: unsupported}]
`
	etcdBuildYAML = `layouts: [{id: a, dir: cmd/etcd, gitShaVariable: example.com/v.SHA}]
`
	goplsYAML = `oldestGo: "1.25"
readings: [{id: a, mode: module}]
`
)

// selected は、ディレクトリ dir を渡したときに、登録された実装が返すソースとコンポーネントの定義。
func selected(t *testing.T, dir string) (map[domain.SourceName]domain.SourceDefinition, map[domain.ComponentName]domain.ComponentDefinition) {
	t.Helper()
	env := Env{WorkDir: t.TempDir(), Definitions: definitions.Open(dir)}
	sc, err := sourceCatalogs.Select(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	cc, err := componentCatalogs.Select(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	srcs, err := sc.Sources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	comps, err := cc.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	sources := map[domain.SourceName]domain.SourceDefinition{}
	for _, s := range srcs {
		sources[s.Name] = s
	}
	components := map[domain.ComponentName]domain.ComponentDefinition{}
	for _, c := range comps {
		components[c.Name] = c
	}
	return sources, components
}

// 外の定義で、ソースを置き換え、足し、足したソースを使うようにコンポーネントを置き換えられる。
func TestExternalDefinitionsReachTheCatalogs(t *testing.T) {
	sources, components := selected(t, writeDefinitions(t, map[string]string{
		"sources/kubernetes.yaml": oldKubernetesYAML,
		"sources/old.yaml":        secondSourceYAML,
		"components/x.yaml":       schedulerYAML,
	}))
	if got := sources["kubernetes"].Default.Ref; got != "v1.30.0" {
		t.Errorf("kubernetes ref = %q, want v1.30.0", got)
	}
	if got := sources["kubernetes-old"].Default.Ref; got != "v1.29.0" {
		t.Errorf("kubernetes-old ref = %q, want v1.29.0", got)
	}
	if sources["etcd"].Follow == nil {
		t.Error("the built-in etcd source is gone")
	}
	if got := components["kube-scheduler"]; got.Source != "kubernetes-old" || !slices.Contains(got.Args, "--v=4") {
		t.Errorf("kube-scheduler = %+v", got)
	}
	if len(components) != len(componentbuiltin.ControlPlane()) {
		t.Errorf("got %d components, want the built-in ones", len(components))
	}
}

// エラーのある種類だけがデフォルトの定義に戻り、ほかの種類の外の定義はそのまま使う。
func TestInvalidExternalDefinitionsFallBackPerKind(t *testing.T) {
	const github = "https://github.com/kubernetes/kubernetes"
	source := func(location, ref string) string {
		return "sources:\n  - name: kubernetes\n    default: {location: \"" + location + "\", ref: \"" + ref + "\"}\n"
	}
	for name, tc := range map[string]struct{ file, body, reason string }{
		"file location":             {"sources/x.yaml", source("/etc", "main"), "https URL"},
		"command transport":         {"sources/x.yaml", source("ext::sh -c id", "main"), "https URL"},
		"plain http":                {"sources/x.yaml", source("http://github.com/kubernetes/kubernetes", "main"), "https URL"},
		"other host":                {"sources/x.yaml", source("https://github.com.example.com/k", "main"), "https URL"},
		"password in the URL":       {"sources/x.yaml", source("https://u:p@github.com/k/k", "main"), "https URL"},
		"option as a ref":           {"sources/x.yaml", source(github, "--upload-pack=id"), "default.ref"},
		"unknown reader":            {"sources/x.yaml", "sources:\n  - name: etcd\n    follow: {from: kubernetes, reader: shell, name: etcd, location: https://github.com/etcd-io/etcd}\n", `"shell" is not registered`},
		"new component":             {"components/x.yaml", strings.Replace(schedulerYAML, "name: kube-scheduler", "name: other", 1), "not supported yet"},
		"undefined source":          {"components/x.yaml", schedulerYAML, `undefined source "kubernetes-old"`},
		"unknown builder":           {"components/x.yaml", strings.NewReplacer("kubernetes-old", "kubernetes", "builder: kubernetes", "builder: shell").Replace(schedulerYAML), `"shell" is not registered`},
		"make function as target":   {"components/x.yaml", strings.Replace(schedulerYAML, "cmd/kube-scheduler", "$(shell id)", 1), "buildTarget"},
		"target out of the tree":    {"components/x.yaml", strings.Replace(schedulerYAML, "cmd/kube-scheduler", "../x", 1), "buildTarget"},
		"other target elsewhere":    {"components/x.yaml", strings.Replace(schedulerYAML, "    buildTarget: cmd/kube-scheduler\n", "    buildTarget: cmd/kube-scheduler\n    buildTargets: [{id: a, conditions: [{fact: \"file:a\", op: present}], target: ../x}]\n", 1), "buildTarget"},
		"ready URL elsewhere":       {"components/x.yaml", strings.Replace(schedulerYAML, "127.0.0.1", "example.com", 1), "localhost"},
		"other API server port":     {"components/x.yaml", "components:\n  - name: kube-apiserver\n    source: kubernetes\n    builder: kubernetes\n    buildTarget: cmd/kube-apiserver\n    args: [\"--secure-port=8443\"]\n", "--secure-port=6443"},
		"API server port twice":     {"components/x.yaml", "components:\n  - name: kube-apiserver\n    source: kubernetes\n    builder: kubernetes\n    buildTarget: cmd/kube-apiserver\n    args: [\"--secure-port=6443\", \"--secure-port=8443\"]\n", "--secure-port=6443"},
		"template in a shared key":  {"components/x.yaml", "components:\n  - name: kube-scheduler\n    source: kubernetes\n    builder: kubernetes\n    buildTarget: cmd/kube-scheduler\n    certificates: [{name: shared, commonName: \"{{host:etcd}}\", usage: server}]\n  - name: kube-proxy\n    source: kubernetes\n    builder: kubernetes\n    buildTarget: cmd/kube-proxy\n    certificates: [{name: shared, commonName: \"{{host:etcd}}\", usage: server}]\n", "must not contain"},
		"other shared key":          {"components/x.yaml", "components:\n  - name: kube-scheduler\n    source: kubernetes\n    builder: kubernetes\n    buildTarget: cmd/kube-scheduler\n    certificates: [{name: service-account, commonName: x, usage: server}]\n", "service-account"},
		"linker as a make variable": {"kubernetes-build/x.yaml", strings.Replace(kubernetesBuildYAML, "DBG=1", "GOLDFLAGS=-extld=sh", 1), "-extld=sh"},
		"etcd out of the tree":      {"etcd-build/x.yaml", strings.Replace(etcdBuildYAML, "cmd/etcd", "../x", 1), "not a path inside the source"},
		"Delve from elsewhere":      {"delve/x.yaml", strings.Replace(delveYAML, "version: v1.26.3", "version: v1.26.3/../x", 1), "in the form v1.2.3"},
		"Go version from outside":   {"go-version/x.yaml", "files: [{path: ../secret, format: plain}]\n", "not a file inside"},
		"unknown version reader":    {"kubernetes-version/x.yaml", "rules: [{name: a, reader: shell, path: a, pattern: '(.)'}]\n", `unknown reader "shell"`},
		"dependency from outside":   {"dependencies/x.yaml", "files: [{path: /etc/passwd, format: dependencies-yaml}]\n", "not a file inside"},
		"skew with itself":          {"version-skew/x.yaml", "rules: [{component: a, reference: a, limits: [{}]}]\n", "are the same"},
		"unknown gopls mode":        {"gopls/x.yaml", strings.Replace(goplsYAML, "module", "shell", 1), `unknown mode "shell"`},
	} {
		t.Run(name, func(t *testing.T) {
			dir := writeDefinitions(t, map[string]string{tc.file: tc.body})
			builtin, _ := selected(t, "")
			sources, components := selected(t, dir)
			if got, want := sources["kubernetes"].Default.Ref, builtin["kubernetes"].Default.Ref; got != want {
				t.Errorf("kubernetes ref = %q, want the built-in %s", got, want)
			}
			if got := components["kube-scheduler"].Source; got != "kubernetes" {
				t.Errorf("kube-scheduler source = %q, want the built-in kubernetes", got)
			}
			report, err := definitionReport(definitions.Read(dir))
			if err != nil {
				t.Fatal(err)
			}
			used, problems := definitionLines(report)
			kind := filepath.Dir(tc.file)
			if len(used) != 0 || len(problems) != 1 || !strings.Contains(problems[0], tc.reason) || !strings.Contains(problems[0], kind) {
				t.Errorf("used %q, problems %q, want one problem of %s with %q", used, problems, kind, tc.reason)
			}
		})
	}
	t.Run("the other kind still applies", func(t *testing.T) {
		sources, components := selected(t, writeDefinitions(t, map[string]string{
			"sources/kubernetes.yaml": oldKubernetesYAML,
			"components/x.yaml":       "components: [{nme: x}]",
		}))
		if sources["kubernetes"].Default.Ref != "v1.30.0" || components["kube-scheduler"].Source != "kubernetes" {
			t.Errorf("sources = %v, components = %v", sources, components)
		}
	})
}

// 1つのファイルに表の全部を書く種類（ビルド、Delve、gopls）も、外の定義で置き換えられ、読み直したあとの定義で動く。
func TestExternalToolDefinitionsReachTheAdapters(t *testing.T) {
	dir := writeDefinitions(t, nil)
	env := Env{WorkDir: t.TempDir(), Definitions: definitions.Open(dir)}
	all, err := builders.All(env)
	if err != nil {
		t.Fatal(err)
	}
	src := domain.BuildSource{Dir: t.TempDir(), GoVersion: "1.26.2"}
	src.Resolved.Commit = strings.Repeat("a", 40)
	for name, body := range map[string]string{"go.mod": "module go.etcd.io/etcd/v3\n", "hack/lib/golang.sh": "goldflags=\"all=-s -w ${GOLDFLAGS:-}\"\n"} {
		p := filepath.Join(src.Dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := delveConfig(env)
	if err != nil {
		t.Fatal(err)
	}
	// uses は、いまの定義で動いているものが外の定義なら、その種類の名前を返す。
	uses := func() (kinds []string) {
		if p, err := all[kubebuilder.Name].Plan(src, "cmd/kube-proxy"); err == nil && slices.Contains(p.Command.Args, "GOGCFLAGS=-trimpath=") {
			kinds = append(kinds, "kubernetes-build")
		}
		if p, err := all[etcdbuilder.Name].Plan(src, etcdbuilder.Target); err == nil && slices.Contains(p.Command.Args, "./cmd/etcd") {
			kinds = append(kinds, "etcd-build")
		}
		if v, err := cfg.Definition().VersionFor("go1.26.2"); err == nil && v == "v1.26.3" {
			kinds = append(kinds, "delve")
		}
		return kinds
	}
	if got := uses(); len(got) != 0 {
		t.Errorf("without external definitions: %q", got)
	}
	external := writeDefinitions(t, map[string]string{
		"kubernetes-build/x.yaml": kubernetesBuildYAML, "etcd-build/x.yaml": etcdBuildYAML, "delve/x.yaml": delveYAML, "gopls/x.yaml": goplsYAML,
	})
	if err := os.CopyFS(dir, os.DirFS(external)); err != nil {
		t.Fatal(err)
	}
	env.Definitions.Reload()
	if got, want := uses(), []string{"kubernetes-build", "etcd-build", "delve"}; !slices.Equal(got, want) {
		t.Errorf("after the reload: external definitions of %q, want %q", got, want)
	}
	gopls, err := definitions.CurrentWhole(goplsDefinition, env.Definitions)
	if err != nil {
		t.Fatal(err)
	}
	if d := gopls(); d.OldestGo != "1.25" || len(d.Readings) != 1 {
		t.Errorf("gopls definition = %+v", d)
	}
	report, err := definitionReport(env.Definitions.Set())
	if err != nil {
		t.Fatal(err)
	}
	if used, problems := definitionLines(report); len(used) != 4 || len(problems) != 0 {
		t.Errorf("used %q, problems %q, want 4 kinds in use", used, problems)
	}
}

// バージョンの読み方も、外の定義で置き換えられ、読み直したあとの定義で読む。
func TestExternalVersionDefinitionsReachTheReaders(t *testing.T) {
	dir := writeDefinitions(t, nil)
	env := Env{WorkDir: t.TempDir(), Definitions: definitions.Open(dir)}
	goVersions, err := definitions.CurrentWhole(goVersionDefinition, env.Definitions)
	if err != nil {
		t.Fatal(err)
	}
	kubeVersions, err := definitions.CurrentWhole(kubernetesVersionDefinition, env.Definitions)
	if err != nil {
		t.Fatal(err)
	}
	readers, err := dependencyReaders.All(env)
	if err != nil {
		t.Fatal(err)
	}
	// デフォルトの定義が読む場所には何もなく、外の定義が読む versions.txt だけにバージョンがある。
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "versions.txt"), []byte("1.26\netcd=3.6.8\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	readFile := func(name string) ([]byte, error) {
		b, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			return nil, fmt.Errorf("%w: %w", err, domain.ErrNotFound)
		}
		return b, nil
	}
	noFiles := func(string) ([]domain.DirEntry, error) { return nil, nil }
	check := func(ok bool) {
		t.Helper()
		if _, err := goVersions().Read(func(string) ([]byte, error) { return []byte("1.26"), nil }); err != nil {
			t.Errorf("Go version: %v", err)
		}
		if v, err := kubeVersions().Read(readFile, noFiles); (err == nil) != ok || ok && v.String() != "1.26" {
			t.Errorf("Kubernetes version = %v, %v, want it to be read: %v", v, err, ok)
		}
		if v, err := readers["kubernetes"].Read(t.Context(), src, "etcd"); (err == nil) != ok || ok && v.Version != "3.6.8" {
			t.Errorf("etcd version = %+v, %v, want it to be read: %v", v, err, ok)
		}
	}
	check(false)
	external := writeDefinitions(t, map[string]string{
		"go-version/x.yaml":         "files: [{path: versions.txt, format: plain}]\n",
		"kubernetes-version/x.yaml": "rules: [{name: a, reader: file-text, path: versions.txt, pattern: '(?m)^([0-9.]+)$'}]\n",
		"dependencies/x.yaml":       "files: [{path: versions.txt, format: line, name: etcd, pattern: '^etcd=(.+)$'}]\n",
	})
	if err := os.CopyFS(dir, os.DirFS(external)); err != nil {
		t.Fatal(err)
	}
	env.Definitions.Reload()
	check(true)
	if got := goVersions(); len(got.Files) != 1 || got.Files[0].Path != "versions.txt" || len(got.Replacements) != 0 {
		t.Errorf("Go version rules = %+v, want the external one", got)
	}
}

// 登録した種類はすべて、外の定義がないときにデフォルトの定義で通る（必須の項目と、デフォルトの定義そのものの確認）。
func TestRegisteredDefinitionKinds(t *testing.T) {
	report, err := definitionReport(definitions.Set{})
	if err != nil {
		t.Fatal(err)
	}
	if used, problems := definitionLines(report); len(used)+len(problems) != 0 {
		t.Errorf("got %q and %q, want nothing to report", used, problems)
	}
}

// 読んだファイル、置き換え、追加と、使わなかったものを報告する。
func TestDefinitionLines(t *testing.T) {
	report, err := definitionReport(definitions.Read(writeDefinitions(t, map[string]string{
		"sources/a.yaml": oldKubernetesYAML,
		"sources/b.yaml": secondSourceYAML,
		"source/c.yaml":  secondSourceYAML,
	})))
	if err != nil {
		t.Fatal(err)
	}
	used, problems := definitionLines(report)
	if len(used) != 1 || !strings.Contains(used[0], "sources/a.yaml (sha256:") || !strings.Contains(used[0], "置き換え: kubernetes、追加: kubernetes-old") {
		t.Errorf("used = %q", used)
	}
	if len(problems) != 1 || !strings.Contains(problems[0], "使わない定義: source") {
		t.Errorf("problems = %q", problems)
	}
}

// クラスタの起動とビルドし直しの前と、エージェントが定義を読むたびに、ディレクトリを読み直す。
func TestStartingRereadsTheDefinitions(t *testing.T) {
	dir := writeDefinitions(t, nil)
	store := definitions.Open(dir)
	current, err := sourceDefinitions.Current(store)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := componentCatalogs.Select(Env{WorkDir: t.TempDir(), Definitions: store}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	cluster := rereadingCluster{Cluster: startedCluster{}, store: store, log: slog.New(slog.NewTextHandler(&log, nil))}
	for i, start := range []func() error{
		func() error { _, err := cluster.Start(t.Context(), domain.StartSpec{}); return err },
		func() error {
			_, err := cluster.Rebuild(t.Context(), "etcd", domain.Settings{})
			return err
		},
		func() error {
			_, err := cluster.RebuildEdited(t.Context(), "etcd", domain.Settings{}, "")
			return err
		},
		func() error {
			_, _, err := rereadingRestarter{ComponentRestarter: startedCluster{}, store: store, log: slog.New(slog.DiscardHandler)}.RestartFailed(t.Context(), "etcd")
			return err
		},
		func() error {
			_, err := rereadingCatalog{ComponentCatalog: catalog, store: store, onProblem: func(err error) { t.Error(err) }}.Get(t.Context(), "etcd")
			return err
		},
	} {
		ref := fmt.Sprintf("v1.30.%d", i)
		body := strings.Replace(oldKubernetesYAML, "v1.30.0", ref, 1)
		if err := os.MkdirAll(filepath.Join(dir, "sources"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sources", "kubernetes.yaml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := start(); err != nil {
			t.Fatal(err)
		}
		if got := current()[0].Default.Ref; got != ref {
			t.Errorf("operation %d: ref = %q, want %q", i, got, ref)
		}
	}
	if !strings.Contains(log.String(), "sources/kubernetes.yaml") {
		t.Errorf("log %q does not name the file", log.String())
	}
}

// startedCluster は、起動の操作に成功するだけの httpapi.Cluster。
type startedCluster struct{ httpapi.Cluster }

func (startedCluster) Start(context.Context, domain.StartSpec) ([]domain.PreparedSource, error) {
	return nil, nil
}

func (startedCluster) RestartFailed(context.Context, domain.ComponentName) (domain.Process, bool, error) {
	return domain.Process{}, true, nil
}

func (startedCluster) Rebuild(context.Context, domain.ComponentName, domain.Settings) (domain.Process, error) {
	return domain.Process{}, nil
}

func (startedCluster) RebuildEdited(context.Context, domain.ComponentName, domain.Settings, domain.EditVersionID) (domain.Process, error) {
	return domain.Process{}, nil
}

// エージェントが起動のときに読んだ外の定義にエラーがあれば、デフォルトの定義で起動し、エラーを知らせる。
func TestRereadingCatalogReportsProblems(t *testing.T) {
	store := definitions.Open(writeDefinitions(t, map[string]string{"components/x.yaml": "components: [{nme: x}]"}))
	catalog, err := componentCatalogs.Select(Env{WorkDir: t.TempDir(), Definitions: store}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var problems []error
	c := rereadingCatalog{ComponentCatalog: catalog, store: store, onProblem: func(err error) { problems = append(problems, err) }}
	if def, err := c.Get(t.Context(), "etcd"); err != nil || def.Source != "etcd" {
		t.Errorf("Get = %+v, %v, want the built-in etcd", def, err)
	}
	if len(problems) != 1 || !strings.Contains(problems[0].Error(), "components/x.yaml") {
		t.Errorf("problems = %v, want the error in components/x.yaml", problems)
	}
}

// 画面の「読み直す」は、ディレクトリを読み直し、そのあとの Report も新しい中身で答える。
func TestDefinitionControl(t *testing.T) {
	dir := writeDefinitions(t, map[string]string{"sources/a.yaml": oldKubernetesYAML})
	c := definitionControl{store: definitions.Open(dir), log: slog.New(slog.DiscardHandler)}
	sources := func(r domain.DefinitionReport, err error) domain.DefinitionKindReport {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if r.Dir != dir || len(r.Kinds) != len(definitionKinds) {
			t.Errorf("report of %q with %d kinds, want %q with %d", r.Dir, len(r.Kinds), dir, len(definitionKinds))
		}
		i := slices.IndexFunc(r.Kinds, func(k domain.DefinitionKindReport) bool { return k.Kind == "sources" })
		return r.Kinds[i]
	}
	if got := sources(c.Report()); !slices.Equal(got.Replaced, []string{"kubernetes"}) || len(got.Files) != 1 || got.Files[0].Path != "sources/a.yaml" || got.Files[0].SHA256 == "" {
		t.Errorf("sources = %+v, want kubernetes replaced by sources/a.yaml", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "sources", "a.yaml"), []byte("sources: [{nme: x}]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := sources(c.Report()); len(got.Errors) != 0 {
		t.Errorf("Report read the directory again: %v", got.Errors)
	}
	if got := sources(c.Reload()); len(got.Errors) != 1 {
		t.Errorf("Reload = %+v, want the error of the changed file", got)
	}
	if got := sources(c.Report()); len(got.Errors) != 1 {
		t.Errorf("Report after Reload = %+v, want the error", got)
	}
}
