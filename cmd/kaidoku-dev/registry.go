package main

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forkcapture"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 実装の登録の定義（composition root）。
//
// 拡張点（port の interface）ごとに registry を1つ持つ。実装は、実装のパッケージと、登録を書いた
// register_<拡張点>_<実装名>.go を1つ足すだけで組み込める。登録は各ファイルの init の中で行うので、
// ほかの実装の登録や、このファイルを書き換えなくてよい（ほかの Issue の登録と git の衝突が起きない）。
//
//	// register_sourcefetcher_git.go
//	func init() {
//		sourceFetchers.Register("git", func(env Env) (port.SourceFetcher, error) { return gitfetcher.New(env.WorkDir) })
//	}
//
// どの実装を使うかは、起動のときの `-use <拡張点>=<実装名>` で決める。指定がなければ、フェイク実装（"fake"）以外の
// 実装が1つだけ登録されていればそれを、1つもなければフェイク実装を使う。フェイク実装以外が2つ以上あるときは、指定を求める。
// フェイク実装はテストのときだけ登録する（register_fake_test.go）。本番のバイナリには入れない。
// 拡張点を新しく足すときは、ここに registry を1つ足し、組み立ての run にその拡張点を渡す。

// Fake はフェイク実装の登録名（register_fake_test.go）。
const Fake = "fake"

// Env は、実装を作るときに渡す、起動の設定。認証情報はここ（設定）から渡し、リポジトリの外に置く。
type Env struct {
	// WorkDir は、バックエンドが作業に使うディレクトリ（絶対パス）。
	WorkDir string
	// Use は、起動のときの -use の指定（拡張点の名前から実装の名前）。ほかの拡張点の実装を組み合わせて作る実装が、
	// 同じ実装を選ぶのに使う。
	Use map[string]string
	// Catalog は、選んだ port.ComponentCatalog。componentcatalog より後に作る拡張点（componentruntime）に渡す。
	// それより前に作る拡張点では nil。
	Catalog port.ComponentCatalog
	// KubernetesCredentials は、コンテナのエージェントのとき、Mac がコンテナに置いた Kubernetes の認証局と鍵
	// （domain.AgentCredentials の Kubernetes、docs/decisions/0014-cluster-ca-across-boxes.md）。componentruntime が
	// コンポーネントの証明書のディレクトリに置く。Mac の上で動かすときは nil。
	KubernetesCredentials map[string][]byte
	// Components は、コンテナのエージェントのとき、このコンテナに置いたコンポーネント（-component）。componentruntime は
	// これを受け持つコンポーネントにし、ほかのコンテナに置いたコンポーネントへの依存を確かめない（その順番はバックエンドが守る）。
	// Mac の上で動かすときは nil（カタログのすべてを受け持つ）。
	Components []domain.ComponentName
	// Hosts、BindAddress、AdvertiseAddress は、コンテナのエージェントのとき、起動の引数のひな形の {{host:<名前>}}、
	// {{bind}}、{{advertise}} の値（-host、-bind、-advertise）。空なら componentruntime のデフォルト（127.0.0.1）。
	Hosts            map[domain.ComponentName]string
	BindAddress      string
	AdvertiseAddress string
	// DelveDir は、コンテナのエージェントのとき、Delve のディレクトリ（-delve-dir、docs/decisions/0015-delve-in-shared-volume.md）。
	// componentruntime はビルドのあとにここへ Delve を入れ、Delve を使う拡張点はここの dlv を動かす。空なら
	// mise exec で動かす。
	DelveDir string
	// PodCIDR は、模擬する Node が Pod に IP を配る範囲（Node の spec.podCIDR。
	// docs/decisions/0024-pod-sandbox-and-node-runtime.md）。模擬する Node の Box のエージェントでは -pod-cidr の値で、
	// sandbox の実装がサンドボックスに IP を配るのに使う。バックエンドの Box では nodesimulator が spec.podCIDR に書く。
	PodCIDR string
	// NodeIP は、バックエンドの Box のとき、模擬する Node の Box の IP。nodesimulator が Node の InternalIP に書く
	// （kube-proxy がこれを Node の IP とみなす）。空なら書かない。
	NodeIP string
	// Kubeconfig は、バックエンドがクラスタに接続する admin の kubeconfig のパス。バックエンドのコンテナのとき、置かれた
	// 認証局で作ったもの（backendkubeconfig.go）。空なら <WorkDir>/components/certs/admin.kubeconfig
	// （1つのプロセスで、componentruntime/process が書くもの）。
	Kubeconfig string
	// Definitions は、外の定義のディレクトリ（-definitions）。定義の表を使う実装は、definitions.Kind.Current に渡して、
	// デフォルトの定義に外の定義を重ねたいまの定義を得る（definitions.go）。nil ならデフォルトの定義だけを使う。
	Definitions *definitions.Store
	// Releases は、最後に確かめた正式リリースのタグ（releases.go）。正式リリースの一覧を組み立てるときは必須。nil なら、最新の
	// 正式リリースを使うソースの定義も、書いてある参照先を使う。
	Releases *usecase.KnownReleases
	// SourceOutput は、起動のためにソースを取得するコマンドの出力を受け取る関数。クラスタの操作に使う sourcefetcher を newCluster が作るとき
	// だけ入れる。nil なら出力は記録しない。
	SourceOutput func(domain.CommandOutput)
	// SourceHistory は、初めて使うリポジトリの残りの履歴を、あとからダウンロードするための関数。SourceOutput と同じときだけ入れる。Report が
	// nil なら、起動の前にすべての履歴をダウンロードする。
	SourceHistory sourceHistory
}

// sourceHistory は、残りの履歴のダウンロードを始めてよくなるまで待つ関数と、状態を受け取る関数。
type sourceHistory struct {
	Wait   func(context.Context) error
	Report func(domain.HistoryDownload)
}

// registry は、1つの拡張点の実装の登録。
type registry[T any] struct {
	point     string
	mu        sync.Mutex
	factories map[string]func(Env) (T, error)
}

// registries は、すべての拡張点の名前から、登録されている実装の名前を引く。-use の検査に使う。
var registries = struct {
	sync.Mutex
	names map[string]func() []string
}{names: map[string]func() []string{}}

func newRegistry[T any](point string) *registry[T] {
	r := &registry[T]{point: point, factories: map[string]func(Env) (T, error){}}
	registries.Lock()
	defer registries.Unlock()
	registries.names[point] = r.Names
	return r
}

// Register は実装を登録する。名前が重なったら、組み込みの間違いなので panic する。
func (r *registry[T]) Register(name string, factory func(Env) (T, error)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.factories[name]; dup {
		panic(fmt.Sprintf("%s: implementation %q is registered twice", r.point, name))
	}
	r.factories[name] = factory
}

// Names は、登録された実装の名前を並べて返す。
func (r *registry[T]) Names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.factories))
	for n := range r.factories {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Select は、use で指定された、なければデフォルトの実装を作って返す。
func (r *registry[T]) Select(env Env, use map[string]string) (T, error) {
	var zero T
	name, ok := use[r.point]
	if !ok {
		var err error
		if name, err = r.defaultName(); err != nil {
			return zero, err
		}
	}
	r.mu.Lock()
	factory, ok := r.factories[name]
	r.mu.Unlock()
	if !ok {
		return zero, fmt.Errorf("%s: no implementation named %q (registered: %s)", r.point, name, strings.Join(r.Names(), ", "))
	}
	v, err := factory(env)
	if err != nil {
		return zero, fmt.Errorf("%s: create %q: %w", r.point, name, err)
	}
	return v, nil
}

// selectIfUsed は、env.Use で r の拡張点が指定されているときだけ実装を選ぶ。指定がなければゼロ値を返す。
// 指定がないときにデフォルトの実装を選ばない拡張点（エージェントのアタッチしなど）に使う。
func selectIfUsed[T any](r *registry[T], env Env) (T, error) {
	if _, ok := env.Use[r.point]; !ok {
		var zero T
		return zero, nil
	}
	return r.Select(env, env.Use)
}

func (r *registry[T]) defaultName() (string, error) {
	names := r.Names()
	others := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == Fake })
	switch {
	case len(others) == 1:
		return others[0], nil
	case len(others) == 0 && len(names) == 1:
		return Fake, nil
	case len(names) == 0:
		return "", fmt.Errorf("%s: no implementation is registered", r.point)
	default:
		return "", fmt.Errorf("%s: several implementations are registered (%s): choose one with -use %s=<name>", r.point, strings.Join(names, ", "), r.point)
	}
}

// All は、登録されたすべての実装を名前で引ける形で返す。名前で選ぶ拡張点（ビルドの方法、依存の情報の読み方）に使う。
func (r *registry[T]) All(env Env) (map[string]T, error) {
	out := map[string]T{}
	for _, name := range r.Names() {
		r.mu.Lock()
		factory := r.factories[name]
		r.mu.Unlock()
		v, err := factory(env)
		if err != nil {
			return nil, fmt.Errorf("%s: create %q: %w", r.point, name, err)
		}
		out[name] = v
	}
	return out, nil
}

// 拡張点ごとの登録。実装は register_<拡張点>_<実装名>.go の init で足す。
// 名前は、internal/adapter/<名前> のディレクトリの名前に合わせる。
var (
	sourceFetchers    = newRegistry[port.SourceFetcher]("sourcefetcher")
	componentCatalogs = newRegistry[port.ComponentCatalog]("componentcatalog")
	sourceCatalogs    = newRegistry[port.SourceCatalog]("sourcecatalog")
	// componentRuntimes は集約（port.ComponentRuntime）。ビルド、プロセス、データの初期化は同じ状態を共有するので、
	// 1つの実装で受ける。
	componentRuntimes = newRegistry[port.ComponentRuntime]("componentruntime")
	builders          = newRegistry[port.Builder]("builder")
	dependencyReaders = newRegistry[port.DependencyReader]("dependencyreader")
	// traceStores は、UI のトレースの表示（httpapi の TraceService）と、トレースの記録（usecase.Recorder）に同じ実装を渡す。
	traceStores = newRegistry[port.TraceStore]("tracestore")
	// sourceEdits は、読む画面でソースを書き換えたバージョンの保存先。書き換えのバージョンでのビルドし直し（usecase.Cluster）に渡す。
	sourceEdits = newRegistry[port.SourceEdits]("sourceedits")
	// goalStores は、ゴールの保存先（docs/decisions/0031-goal-store.md）。ゴールの操作（usecase.Goals）に渡す。
	goalStores = newRegistry[port.GoalStore]("goalstore")
	// featureGateSources と flagDocSources は、詳細ページの設定値と feature gate の一覧（usecase.ComponentSettingsView）に渡す。
	featureGateSources = newRegistry[port.FeatureGateSource]("featuregatesource")
	flagDocSources     = newRegistry[port.FlagDocSource]("flagdocsource")
	// factSources は、参照先で使える機能を決める事実の出どころ（docs/decisions/0036-dynamic-capabilities.md）。すべて（All）を
	// usecase.FactCollector に渡す（features.go）。
	factSources = newRegistry[port.FactSource]("factsource")
	// kindDefinitionSources と flagDefinitionSources は、説明パネルの定義のタブ（usecase.NameDefinitions）に渡す。
	kindDefinitionSources = newRegistry[port.KindDefinitionSource]("kinddefinitionsource")
	flagDefinitionSources = newRegistry[port.FlagDefinitionSource]("flagdefinitionsource")
	// docsSources は、説明パネルの「使い方」のタブ（公式ドキュメントのページ）に渡す（#773）。
	docsSources = newRegistry[port.DocsSource]("docssource")

	// tracers は、トレースの記録（usecase.Recorder、recording.go）に渡す。-use で選んだときだけ記録を組み立てる
	// （バックエンドのコンテナでは、選ばずにコンテナのエージェント越しの実装を使う）。本物の実装は ebpf（Linux だけ）と delve。
	tracers = newRegistry[port.Tracer]("tracer")
	// netObservers は、トレースの記録が Service へのアクセスを観測するのに使う（docs/decisions/0030-service-access-events.md）。
	// tracers と同じく -use で選んだときだけ使う（バックエンドのコンテナでは、選ばずにコンテナのエージェント越しの実装を使う）。
	// 本物の実装は ebpf（Linux だけ）で、コンテナのエージェントがコンテナの network namespace にアタッチする。
	netObservers = newRegistry[port.NetObserver]("netobserver")
	// debuggers は、まだどのユースケースも使わない（ブレークポイントのユースケースの Issue で run に渡す）。
	// 本物の実装（delve）は tracers の delve と同じパッケージにある。
	debuggers = newRegistry[port.Debugger]("debugger")
	// correlationRules は、関連付けのルールの組。ルールは1つずつが port.CorrelationRule で、トレースはすべてのルールで
	// 関連付けるので、組を1つの実装として選ぶ。トレースの記録に渡す。
	correlationRules = newRegistry[[]port.CorrelationRule]("correlationrule")
	// objectIdentifiers は、イベントが指すオブジェクトの読み方。トレースの記録が、送信したデータに関係する処理に絞るのに
	// 使う（docs/decisions/0016-trace-filtering.md）。本物の実装は関連付けのルールと同じ correlationrule/builtin にある。
	objectIdentifiers = newRegistry[port.ObjectIdentifier]("objectidentifier")
	// probeCatalogs は、観測する箇所の定義。トレースの記録に渡す。
	probeCatalogs = newRegistry[port.ProbeCatalog]("probecatalog")
	// lineInfoSources は、ソースコードで選んだ行の周辺情報（usecase.LineDetails、#380）に渡す。
	lineInfoSources = newRegistry[port.LineInfoSource]("lineinfosource")

	// objectTypeSources と objectSubmitters は、UI のデータの送信（httpapi の ObjectService）に渡す。本物の実装
	// （kubernetes）は internal/adapter/objecttypesource/kubernetes と objectsubmitter/kubernetes にあり、2つで同じ
	// kubeconfig を読む。
	objectTypeSources = newRegistry[port.ObjectTypeSource]("objecttypesource")
	objectSubmitters  = newRegistry[port.ObjectSubmitter]("objectsubmitter")
	// objectWatchers は、追跡の重さの測定（usecase.OverheadMeter、#396）が、送信したオブジェクトの変更が落ち着くのを
	// 待つのに使う。本物の実装（kubernetes）は objectSubmitters と同じ kubeconfig を読む。
	objectWatchers = newRegistry[port.ObjectWatcher]("objectwatcher")
	// nodeSimulators は、kubelet を動かさないフェーズ1で Node を模擬する実装。
	nodeSimulators = newRegistry[port.NodeSimulator]("nodesimulator")
	// leaseRemovers は、leader election に加わるコンポーネントを起動する前に、前のプロセスの Lease を消す実装
	// （usecase.ClusterConfig.Leases、docs/experiments/0005-breakpoint-lease.md の案C）。本物の実装は kubernetes。
	leaseRemovers = newRegistry[port.LeaseRemover]("leaseremover")

	// sourceBrowsers と codeNavigators は、ソースコードの閲覧（usecase.SourceView、sourceview.go）に渡す。
	// codeNavigators は、参照先の作業ツリーごとに port.CodeNavigator を作る（codenavigator.go）。
	sourceBrowsers = newRegistry[port.SourceBrowser]("sourcebrowser")
	codeNavigators = newRegistry[codeNavigatorFactory]("codenavigator")

	// dumpers は、コンテナのエージェント（`kaidoku-dev agent`）だけが使う、スナップショットのダンプの取り方
	// （agent.Dumper、internal/adapter/agent/procdump）。eBPF や Delve と同じくコンテナに権限が要るので、-use で選んだときだけ使う。
	dumpers = newRegistry[agent.Dumper]("dumper")

	// dumpOpeners は、コンテナのエージェントだけが使う、ダンプの開き方（agent.DumpOpener、delve.CoreOpener の dlv core）。
	// コンテナに dlv（mise exec でバージョンを選ぶ）が要るので、-use で選んだときだけ使う。
	dumpOpeners = newRegistry[agent.DumpOpener]("dumpopener")

	// forkers は、コンテナのエージェントだけが使う、詳しく記録する関数のスナップショットの作り方（forkcapture.Forker、
	// forksnap のヘルパー。docs/decisions/0019-detailed-functions.md の案G）。ptrace をするのでコンテナに権限が要り、
	// -use で選んだときだけ使う。ダンプの取り方（dumper）と開き方（dumpopener）も選んでいること。
	forkers = newRegistry[forkcapture.Forker]("forker")

	// sandboxes は、模擬する Node の Box のエージェントだけが使う、Pod のサンドボックスの作り方（agent.SandboxAPI、
	// docs/decisions/0024-pod-sandbox-and-node-runtime.md）。Box に pod-network の権限が要るので、-use で選んだときだけ
	// 使う。本物の実装は netns（Linux だけ、internal/adapter/agent/sandboxnet）。
	sandboxes = newRegistry[agent.SandboxAPI]("sandbox")
)
