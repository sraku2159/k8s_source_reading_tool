package main

import (
	"context"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	dumperfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/procdump/fake"
	builderfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/fake"
	codenavigatorfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/fake"
	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	correlationrulefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/fake"
	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	dependencyfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/dependencyreader/fake"
	docssourcefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docssource/fake"
	featuregatefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/fake"
	flagdefinitionfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdefinitionsource/fake"
	flagdocfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdocsource/fake"
	goalstorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	kinddefinitionfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kinddefinitionsource/fake"
	leaseremoverfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/leaseremover/fake"
	librarysourcefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/librarysource/fake"
	lineinfofake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/fake"
	netobserverfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/netobserver/fake"
	nodesimulatorfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/nodesimulator/fake"
	objectidentifierfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectidentifier/fake"
	objectsubmitterfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/fake"
	objecttypesourcefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objecttypesource/fake"
	objectwatcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectwatcher/fake"
	probecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	sourcebrowserfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/fake"
	sourcecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	sourceeditsfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/fake"
	sourcefetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// fakeRepository は、フェイクの取得とフェイクの閲覧が共有する、1つのプロセスに1つのリポジトリ。
var fakeRepository = sync.OnceValue(func() *sourcefetcherfake.Repository {
	return sourcefetcherfake.New("fake", "https://example.invalid/fake")
})

// フェイク実装の登録。このパッケージのテストが、本物の実装の代わりに -use <拡張点>=fake で選ぶ。
// ファイルの名前を _test.go にして、テストのときだけ組み込む（本番のバイナリにはフェイク実装を入れない）。
// 本物の実装の登録は、実装ごとに register_<拡張点>_<実装名>.go に書く（registry.go）。
func init() {
	sourceFetchers.Register(Fake, func(env Env) (port.SourceFetcher, error) {
		return fakeRepository(), nil
	})
	// フェイクの閲覧は、フェイクの取得と同じリポジトリを読む。
	sourceBrowsers.Register(Fake, func(Env) (port.SourceBrowser, error) {
		return sourcebrowserfake.New(fakeRepository()), nil
	})
	librarySources.Register(Fake, func(Env) (port.LibrarySource, error) {
		return librarysourcefake.New("/fake", nil), nil
	})
	componentCatalogs.Register(Fake, func(Env) (port.ComponentCatalog, error) {
		return catalogfake.New(catalogfake.ControlPlane()...)
	})
	sourceCatalogs.Register(Fake, func(Env) (port.SourceCatalog, error) {
		return sourcecatalogfake.New(sourcecatalogfake.ControlPlaneSources()...)
	})
	componentRuntimes.Register(Fake, func(env Env) (port.ComponentRuntime, error) {
		defs, err := env.Catalog.List(context.Background())
		if err != nil {
			return nil, err
		}
		var components []runtimefake.Component
		for _, d := range defs {
			components = append(components, runtimefake.Component{Name: d.Name})
		}
		return runtimefake.New(components...), nil
	})
	// フェイクの設定値と feature gate は、UI をフェイク実装で試すときに一覧が空にならないよう、定義のコンポーネントごとに
	// 1つずつ返す。
	flagDocSources.Register(Fake, func(env Env) (port.FlagDocSource, error) {
		defs, err := env.Catalog.List(context.Background())
		if err != nil {
			return nil, err
		}
		src := flagdocfake.New()
		for _, d := range defs {
			src.Add(d.Name, domain.FlagDoc{Name: "v", Type: "Level", Default: "0", Description: "number for the log level verbosity", Section: "Logs flags"})
		}
		return src, nil
	})
	featureGateSources.Register(Fake, func(env Env) (port.FeatureGateSource, error) {
		defs, err := env.Catalog.List(context.Background())
		if err != nil {
			return nil, err
		}
		names := make([]domain.ComponentName, len(defs))
		for i, d := range defs {
			names[i] = d.Name
		}
		src := featuregatefake.New()
		src.Add(domain.FeatureGate{Name: "FakeGate", Default: false, Stage: domain.StageAlpha}, names...)
		return src, nil
	})
	// フェイクの定義の位置は、何も登録しない（定義のタブは「見つかりません」になる）。
	kindDefinitionSources.Register(Fake, func(Env) (port.KindDefinitionSource, error) { return kinddefinitionfake.New(), nil })
	flagDefinitionSources.Register(Fake, func(Env) (port.FlagDefinitionSource, error) { return flagdefinitionfake.New(), nil })
	docsSources.Register(Fake, func(Env) (port.DocsSource, error) { return docssourcefake.New(), nil })
	builders.Register(catalogfake.Builder, func(Env) (port.Builder, error) { return builderfake.Builder{}, nil })
	dependencyReaders.Register(sourcecatalogfake.DependencyReader, func(Env) (port.DependencyReader, error) {
		return dependencyfake.Reader{}, nil
	})
	tracers.Register(Fake, func(Env) (port.Tracer, error) { return tracerfake.New(), nil })
	netObservers.Register(Fake, func(env Env) (port.NetObserver, error) { return netobserverfake.New(env.Components...), nil })
	debuggers.Register(Fake, func(Env) (port.Debugger, error) { return debuggerfake.New(), nil })
	dumpers.Register(Fake, func(Env) (agent.Dumper, error) { return dumperfake.New(), nil })
	sandboxes.Register(Fake, func(Env) (agent.SandboxAPI, error) { return agenttest.NewSandboxes(), nil })
	correlationRules.Register(Fake, func(Env) ([]port.CorrelationRule, error) {
		return []port.CorrelationRule{correlationrulefake.Rule{
			RuleName: "workqueue-key", Kind: domain.KeyWorkqueueKey, Field: "key", MergeProbe: "workqueue-add",
		}}, nil
	})
	objectIdentifiers.Register(Fake, func(Env) (port.ObjectIdentifier, error) { return objectidentifierfake.Identifier{}, nil })
	probeCatalogs.Register(Fake, func(Env) (port.ProbeCatalog, error) { return probecatalogfake.New(), nil })
	lineInfoSources.Register(Fake, func(Env) (port.LineInfoSource, error) { return lineinfofake.New(), nil })
	// フェイクの種類は、UI をフェイク実装で試すときに一覧が空にならないよう、ConfigMap を1つ返す。
	objectTypeSources.Register(Fake, func(Env) (port.ObjectTypeSource, error) {
		src := objecttypesourcefake.New()
		src.Add(domain.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}, domain.FieldSchema{
			Type: "object",
			Fields: []domain.FieldSchema{
				{Name: "apiVersion", Type: "string", Required: true},
				{Name: "kind", Type: "string", Required: true},
				{Name: "metadata", Type: "object", Required: true, Fields: []domain.FieldSchema{
					{Name: "name", Type: "string", Required: true},
					{Name: "namespace", Type: "string"},
				}},
				{Name: "data", Type: "object", Description: "Data contains the configuration data."},
			},
		}, "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: example\n  namespace: default\ndata: {}\n")
		return src, nil
	})
	objectSubmitters.Register(Fake, func(Env) (port.ObjectSubmitter, error) { return objectsubmitterfake.New(), nil })
	objectWatchers.Register(Fake, func(Env) (port.ObjectWatcher, error) { return objectwatcherfake.New(nil), nil })
	nodeSimulators.Register(Fake, func(Env) (port.NodeSimulator, error) { return nodesimulatorfake.New(), nil })
	leaseRemovers.Register(Fake, func(Env) (port.LeaseRemover, error) { return leaseremoverfake.New(), nil })
	traceStores.Register(Fake, func(Env) (port.TraceStore, error) { return tracestorefake.New(), nil })
	sourceEdits.Register(Fake, func(Env) (port.SourceEdits, error) { return sourceeditsfake.New(), nil })
	goalStores.Register(Fake, func(Env) (port.GoalStore, error) { return goalstorefake.New(), nil })
	codeNavigators.Register(Fake, func(Env) (codeNavigatorFactory, error) {
		return func(string) (port.CodeNavigator, error) { return codenavigatorfake.New(), nil }, nil
	})
}
