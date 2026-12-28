package main

import (
	"context"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	identifierbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectidentifier/builtin"
	probecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// 記録は、追跡の方式を選んだときだけ組み立てる。選ばなければ記録の操作は「組み立てていない」で断り、選べば
// Cluster の起動の結果を待つ（動いているコンポーネントがなければ断る）。追跡の重さの測定も、記録を組み立てた
// ときだけ組み立てる（#396）。
func TestRecordingIsBuiltOnlyWithTracer(t *testing.T) {
	withTracer := useFakes()
	maps.Copy(withTracer, map[string]string{"tracer": Fake, "probecatalog": Fake, "correlationrule": Fake, "objectidentifier": Fake})
	cases := []struct {
		name    string
		use     map[string]string
		wantErr string
		// wantMeasure は、読めないマニフェストで測る要求を送ったときのエラーの種類。組み立てていなければ
		// failed_precondition、組み立てていればマニフェストを読む段階で invalid_argument。
		wantMeasure connect.Code
	}{
		{name: "without tracer", use: useFakes(), wantErr: "recording is not configured", wantMeasure: connect.CodeFailedPrecondition},
		{name: "with tracer", use: withTracer, wantErr: "no running components", wantMeasure: connect.CodeInvalidArgument},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			base := startApp(t, c.use)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			traces := uiv1connect.NewTraceServiceClient(http.DefaultClient, base+"/api")
			_, err := traces.StartRecording(ctx, connect.NewRequest(&uiv1.StartRecordingRequest{}))
			if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("StartRecording = %v, want failed_precondition with %q", err, c.wantErr)
			}
			state, err := traces.GetRecording(ctx, connect.NewRequest(&uiv1.GetRecordingRequest{}))
			if err != nil || state.Msg.GetRecording() {
				t.Errorf("GetRecording = %v, %v, want not recording", state, err)
			}
			_, err = traces.MeasureOverhead(ctx, connect.NewRequest(&uiv1.MeasureOverheadRequest{Manifest: "kind: ConfigMap"}))
			if got := connect.CodeOf(err); got != c.wantMeasure {
				t.Errorf("MeasureOverhead = %v, want %v", err, c.wantMeasure)
			}
		})
	}
}

// オブジェクトの読み方は、フェイク実装と組み込みの実装が登録され、指定がなければ組み込みを選ぶ。
func TestObjectIdentifierRegistry(t *testing.T) {
	if got := objectIdentifiers.Names(); !slices.Equal(got, []string{identifierbuiltin.Name, Fake}) {
		t.Errorf("object identifiers = %v, want [%s %s]", got, identifierbuiltin.Name, Fake)
	}
	o, err := objectIdentifiers.Select(Env{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := o.(identifierbuiltin.Identifier); !ok {
		t.Errorf("default object identifier is %T, want builtin.Identifier", o)
	}
}

// トレースの見出しは、コンポーネントごとの参照先をすべて持つ。代表の参照先は、最も多くのプロセスが使うリポジトリの、最も多くが使うコミットの参照先（同じ数なら起動の順で先のもの）。設定値は
// デフォルトから変えたコンポーネントの分だけ入る。
func TestTraceHeader(t *testing.T) {
	etcd := domain.ResolvedSource{Spec: domain.SourceSpec{Location: "etcd", Ref: "v3.5.0"}, Commit: "e"}
	kube := domain.ResolvedSource{Spec: domain.SourceSpec{Location: "kubernetes", Ref: "v1.27.2"}, Commit: "k"}
	older := domain.ResolvedSource{Spec: domain.SourceSpec{Location: "kubernetes", Ref: "v1.26.0"}, Commit: "o"}
	branch := domain.ResolvedSource{Spec: domain.SourceSpec{Location: "kubernetes", Ref: "release-1.27"}, Commit: "k"}
	target := func(c domain.ComponentName, s domain.ResolvedSource) usecase.Target {
		return usecase.Target{Process: domain.Process{Component: c}, Source: s}
	}
	verbose := domain.Settings{Flags: map[string]string{"v": "4"}}
	settings := func(c domain.ComponentName) domain.Settings {
		if c == "kube-apiserver" {
			return verbose
		}
		return domain.Settings{}
	}
	web := domain.SubmittedObject{Namespace: "default", Name: "web", Operation: domain.OperationCreate}
	cases := []struct {
		name    string
		targets []usecase.Target
		want    domain.TraceHeader
	}{
		{
			name:    "most used source",
			targets: []usecase.Target{target("etcd", etcd), target("kube-apiserver", kube), target("kube-scheduler", kube)},
			want: domain.TraceHeader{Object: web, Source: kube,
				Sources:  map[domain.ComponentName]domain.ResolvedSource{"etcd": etcd, "kube-apiserver": kube, "kube-scheduler": kube},
				Settings: map[domain.ComponentName]domain.Settings{"kube-apiserver": verbose}},
		},
		{
			name:    "tie goes to the first started",
			targets: []usecase.Target{target("etcd", etcd), target("kube-scheduler", kube)},
			want:    domain.TraceHeader{Object: web, Source: etcd, Sources: map[domain.ComponentName]domain.ResolvedSource{"etcd": etcd, "kube-scheduler": kube}},
		},
		{
			name: "mixed versions of kubernetes",
			targets: []usecase.Target{
				target("etcd", etcd), target("kube-controller-manager", older), target("kube-scheduler", kube), target("kube-proxy", kube),
			},
			want: domain.TraceHeader{Object: web, Source: kube, Sources: map[domain.ComponentName]domain.ResolvedSource{
				"etcd": etcd, "kube-controller-manager": older, "kube-scheduler": kube, "kube-proxy": kube,
			}},
		},
		{
			name: "every version of kubernetes differs",
			targets: []usecase.Target{
				target("etcd", etcd), target("kube-apiserver", kube), target("kube-scheduler", older),
			},
			want: domain.TraceHeader{Object: web, Source: kube,
				Sources:  map[domain.ComponentName]domain.ResolvedSource{"etcd": etcd, "kube-apiserver": kube, "kube-scheduler": older},
				Settings: map[domain.ComponentName]domain.Settings{"kube-apiserver": verbose}},
		},
		{
			name: "the same commit by another reference",
			targets: []usecase.Target{
				target("kube-controller-manager", older), target("kube-scheduler", kube), target("kube-proxy", branch),
			},
			want: domain.TraceHeader{Object: web, Source: kube, Sources: map[domain.ComponentName]domain.ResolvedSource{
				"kube-controller-manager": older, "kube-scheduler": kube, "kube-proxy": branch,
			}},
		},
		{
			name: "edited builds",
			targets: []usecase.Target{
				target("kube-apiserver", kube),
				{Process: domain.Process{Component: "kube-scheduler"}, Source: kube, Edit: "e1"},
			},
			want: domain.TraceHeader{Object: web, Source: kube,
				Sources:  map[domain.ComponentName]domain.ResolvedSource{"kube-apiserver": kube, "kube-scheduler": kube},
				Settings: map[domain.ComponentName]domain.Settings{"kube-apiserver": verbose},
				Edits:    map[domain.ComponentName]domain.EditVersionID{"kube-scheduler": "e1"}},
		},
		{
			name: "no targets",
			want: domain.TraceHeader{Object: web},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := traceHeader(web, c.targets, settings); !reflect.DeepEqual(got, c.want) {
				t.Errorf("traceHeader = %+v, want %+v", got, c.want)
			}
		})
	}
}

// 起動の記録の対象は、クラスタの起動なら、まだ動いていないものも含めてすべてのコンポーネント、1つだけビルドし直すなら、
// そのコンポーネントだけにする。
func TestStartTargets(t *testing.T) {
	kube := domain.ResolvedSource{Spec: domain.SourceSpec{Location: "kubernetes", Ref: "v1.36.0"}, Commit: "k"}
	source := func(c domain.ComponentName, edit domain.EditVersionID) usecase.ComponentSource {
		return usecase.ComponentSource{Component: c, Source: domain.PreparedSource{Build: domain.BuildSource{Resolved: kube, Edit: edit}}}
	}
	sources := []usecase.ComponentSource{source("kube-apiserver", ""), source("kube-scheduler", "e1")}
	apiserver := usecase.Target{Process: domain.Process{Component: "kube-apiserver"}, Source: kube}
	scheduler := usecase.Target{Process: domain.Process{Component: "kube-scheduler"}, Source: kube, Edit: "e1"}
	for component, want := range map[domain.ComponentName][]usecase.Target{
		"":               {apiserver, scheduler},
		"kube-scheduler": {scheduler},
	} {
		if got := startTargets(sources, component); !slices.Equal(got, want) {
			t.Errorf("startTargets(%q) = %+v, want %+v", component, got, want)
		}
	}
}

// stoppingRuntime は、コンポーネントを止める前に onStop を呼ぶ実行環境。
type stoppingRuntime struct {
	port.ComponentRuntime
	onStop func()
}

func (r *stoppingRuntime) Stop(ctx context.Context, name domain.ComponentName) error {
	r.onStop()
	return r.ComponentRuntime.Stop(ctx, name)
}

// 設定値を変えた起動の途中（新しいビルドができてから、前のプロセスを止め終わるまで）に記録か測定を始めても、見出しの設定値は、記録する
// 前のプロセスのものにする。最後のビルドの設定値を使うと、参照先は前のプロセスのもの、設定値は次のプロセスのものになる。
func TestTraceHeaderWhileTheNextBuildStarts(t *testing.T) {
	const ref, component = "header-settings", domain.ComponentName("etcd")
	fakeRepository().Commit(domain.Commit{Hash: "5e77", Subject: "for the settings of the header"}, map[string]string{".go-version": "1.26.2\n"}, ref)
	env := Env{WorkDir: t.TempDir(), Use: useFakes()}
	runtime := &stoppingRuntime{ComponentRuntime: newCloseRecorder(t).ComponentRuntime, onStop: func() {}}
	parts, err := newCluster(t.Context(), env, options{workDir: env.WorkDir, use: env.Use, runtime: runtime})
	if err != nil {
		t.Fatal(err)
	}
	at := domain.SourceSpec{Location: "fake", Ref: ref}
	spec := domain.StartSpec{Pins: domain.SourcePins{Sources: map[domain.SourceName]domain.SourceSpec{"kubernetes": at, "etcd": at}}}
	if _, err := parts.cluster.Start(t.Context(), spec); err != nil {
		t.Fatal(err)
	}
	settings := domain.Settings{Flags: map[string]string{"v": "4"}}
	if _, err := parts.cluster.Rebuild(t.Context(), component, settings); err != nil {
		t.Fatal(err)
	}

	recorded := map[string]domain.TraceHeader{}
	runtime.onStop = func() {
		runtime.onStop = func() {} // 1つめを止める前だけ。etcd は最後に止まるので、まだ追跡の対象に入っている。
		control, store := recordingOf(t, parts.cluster)
		for name, start := range map[string]func() (domain.TraceID, error){
			"Start": func() (domain.TraceID, error) { return control.Start(t.Context(), domain.SubmittedObject{}) },
			"StartHeld": func() (domain.TraceID, error) {
				return overheadRecording(control).StartHeld(t.Context(), domain.TraceHeader{})
			},
		} {
			id, err := start()
			if err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			if _, err := control.Stop(t.Context()); err != nil {
				t.Errorf("stop after %s: %v", name, err)
			}
			tr, err := store.Get(t.Context(), id)
			if err != nil {
				t.Errorf("trace of %s: %v", name, err)
			}
			recorded[name] = tr.Header
		}
	}
	spec.ResetSettings = []domain.ComponentName{component}
	if _, err := parts.cluster.Start(t.Context(), spec); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Start", "StartHeld"} {
		if got := recorded[name].Settings[component]; !maps.Equal(got.Flags, settings.Flags) {
			t.Errorf("settings in the header of %s = %+v, want those of the recorded process %+v", name, got, settings)
		}
	}
	if got := parts.cluster.LaunchedSettings(component); len(got.Flags) != 0 {
		t.Errorf("LaunchedSettings after the start = %+v, want the defaults", got)
	}
}

// recordingOf は、cluster のいまのプロセスにアタッチできる、フェイクの追跡の記録と、その保存先を返す。
func recordingOf(t *testing.T, cluster *usecase.Cluster) (recordingControl, port.TraceStore) {
	t.Helper()
	var processes []domain.Process
	var probes []domain.Probe
	for _, target := range cluster.Targets() {
		c := target.Process.Component
		processes = append(processes, target.Process)
		probes = append(probes, domain.Probe{ID: domain.ProbeID("sync-" + string(c)), Component: c, Function: "main.sync", Detail: domain.DetailStep, StepKind: "sync"})
	}
	store := tracestorefake.New()
	recorder, err := usecase.NewRecorder(usecase.RecorderConfig{Tracer: tracerfake.New(processes...), Probes: probecatalogfake.New(probes...), Store: store})
	if err != nil {
		t.Fatal(err)
	}
	tracing, err := usecase.NewTracing(usecase.TracingConfig{Recorder: recorder, Targets: cluster})
	if err != nil {
		t.Fatal(err)
	}
	return recordingControl{tracing: tracing, cluster: cluster}, store
}
