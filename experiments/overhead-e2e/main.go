//go:build experiment && linux

// 実験（#396）: 追跡の重さの測定を、本物の kube-apiserver に対して、記録のユースケース（usecase.Tracing）ごと通して
// 流す。-tracer で追跡の方式を選ぶ。
//
// fake（デフォルト）は、ステップを出さない偽物の追跡で、測定が記録の上限（DefaultMaxDuration）や静かな時間で途中で
// 切れないかと、保存したトレースに組ごとの値が入るかを確かめる。
//
// ebpf は、クラスタで動いているコンポーネントのプロセスに、組み込みの観測の定義と関連付けのルールで本物の eBPF の
// uprobe を付けて、追跡ありとなしの差を測る。root で動かす。
//
// -interleave を付けると、1組ずつ測定を始め直して追跡なしと追跡ありを交互に流す（クラスタの変化が差に混ざって
// いないかを、まとめて流したときと比べるため）。組ごとに別のトレースになる。
//
//	go run -tags experiment ./experiments/overhead-e2e -kubeconfig K -runs 15 -out DIR [-tracer ebpf] [-interleave]
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	rulebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/fake"
	eventfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/fake"
	objectidentifierfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectidentifier/fake"
	kubesubmitter "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/kubernetes"
	kubewatcher "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectwatcher/kubernetes"
	probebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/builtin"
	probecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	tracestorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// staticTargets は、決まったプロセスを返す TargetSource。
type staticTargets []usecase.Target

func (t staticTargets) Targets() []usecase.Target { return t }

// fakeProcess は、-tracer fake のときの追跡する（偽の）プロセス。
var fakeProcess = domain.Process{Component: "kube-apiserver", PID: 1}

// components は、-tracer ebpf のときに追跡するコンポーネントと、そのプロセスの名前（/proc/<pid>/comm）。
var components = []struct {
	name domain.ComponentName
	comm string
}{
	{"etcd", "etcd"},
	{"kube-apiserver", "kube-apiserver"},
	{"kube-controller-manager", "kube-controller"}, // comm は15文字で切れる
	{"kube-scheduler", "kube-scheduler"},
}

// runningTargets は、/proc から components のプロセスを探して、見つかったものを返す。
func runningTargets() (staticTargets, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var targets staticTargets
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		comm, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err != nil {
			continue
		}
		for _, c := range components {
			if strings.TrimSpace(string(comm)) == c.comm {
				targets = append(targets, usecase.Target{Process: domain.Process{Component: c.name, PID: pid}})
			}
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("no cluster process found in /proc")
	}
	return targets, nil
}

// backend は、追跡の方式と、それに合わせた観測の定義、関連付けのルール、追跡するプロセスの組。
type backend struct {
	tracer  port.Tracer
	probes  port.ProbeCatalog
	rules   []port.CorrelationRule
	targets staticTargets
}

func newBackend(kind string) (backend, error) {
	switch kind {
	case "fake":
		return backend{
			tracer:  tracerfake.New(fakeProcess),
			probes:  probecatalogfake.New(domain.Probe{ID: "handler", Component: "kube-apiserver", Function: "k8s.io/apiserver/pkg/endpoints/handlers.createHandler"}),
			rules:   []port.CorrelationRule{fake.Rule{RuleName: "key", Kind: domain.KeyWorkqueueKey, Field: "key"}},
			targets: staticTargets{{Process: fakeProcess}},
		}, nil
	case "ebpf":
		targets, err := runningTargets()
		if err != nil {
			return backend{}, err
		}
		rules, err := rulebuiltin.Rules()
		if err != nil {
			return backend{}, err
		}
		return backend{tracer: ebpf.NewTracer(ebpf.Config{}), probes: probebuiltin.New(), rules: rules, targets: targets}, nil
	default:
		return backend{}, fmt.Errorf("unknown tracer %q (fake or ebpf)", kind)
	}
}

const manifest = `apiVersion: apps/v1
kind: Deployment
metadata: {name: NAME, namespace: default}
spec:
  replicas: 3
  selector: {matchLabels: {app: e2e}}
  template:
    metadata: {labels: {app: e2e}}
    spec: {containers: [{name: c, image: registry.k8s.io/pause:3.10}]}
`

func main() {
	kubeconfig := flag.String("kubeconfig", "", "kubeconfig")
	runs := flag.Int("runs", usecase.DefaultOverheadRuns, "組の数")
	name := flag.String("name", "overhead-e2e", "追跡ありの1組目の名前")
	out := flag.String("out", "traces", "トレースの保存先")
	tracer := flag.String("tracer", "fake", "追跡の方式（fake か ebpf）")
	interleave := flag.Bool("interleave", false, "1組ずつ測定を始め直して、追跡なしと追跡ありを交互に流す")
	samples := flag.String("samples", "", "ホストとプロセスの様子を500msごとに JSONL で書くファイル（空なら書かない）")
	flag.Parse()

	b, err := newBackend(*tracer)
	must(err)
	for _, t := range b.targets {
		log.Printf("target %s pid %d", t.Process.Component, t.Process.PID)
	}

	cfg := kubesubmitter.Config{Kubeconfig: *kubeconfig}
	sub, err := kubesubmitter.NewSubmitter(cfg)
	must(err)
	watcher, err := kubewatcher.NewObjectWatcher(cfg)
	must(err)
	store, err := tracestorefile.New(*out)
	must(err)
	recorder, err := usecase.NewRecorder(usecase.RecorderConfig{
		Tracer:  b.tracer,
		Probes:  b.probes,
		Rules:   b.rules,
		Store:   store,
		Objects: objectidentifierfake.Identifier{},
		Events:  eventfake.New(),
	})
	must(err)
	tracing, err := usecase.NewTracing(usecase.TracingConfig{
		Recorder: recorder,
		Targets:  b.targets,
		OnStop: func(r usecase.StopResult) {
			log.Printf("recording %s stopped: reason %s, err %v", r.ID, r.Reason, r.Err)
		},
	})
	must(err)
	meter, err := usecase.NewOverheadMeter(usecase.OverheadConfig{Submitter: sub, Watcher: watcher, Recording: tracing})
	must(err)

	if *samples != "" {
		f, err := os.Create(*samples)
		must(err)
		defer f.Close()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go sampleHost(ctx, f, b.targets, 500*time.Millisecond)
	}
	start := time.Now()
	o, err := measureAll(meter, store, *name, *runs, *interleave)
	log.Printf("measure took %s, err %v", time.Since(start).Round(time.Second), err)
	if err != nil {
		return
	}
	printOverhead(o)
}

// measureAll は、runs 組を測る。interleave なら1組ずつ測定を始め直し（追跡なし1回、記録を始めて追跡あり1回、
// 止める）、追跡なしと追跡ありを交互に流す。そうでなければ1回の測定で追跡なしの runs 回を先に、追跡ありの runs 回を
// 後にまとめて流す（OverheadMeter のふるまい）。
func measureAll(meter *usecase.OverheadMeter, store port.TraceStore, name string, runs int, interleave bool) (domain.Overhead, error) {
	if !interleave {
		return measureSaved(meter, store, name, runs)
	}
	all := make([]domain.OverheadRun, 0, runs)
	for i := 1; i <= runs; i++ {
		begin := time.Now()
		o, err := measureSaved(meter, store, fmt.Sprintf("%s-%d", name, i), 1)
		log.Printf("pair %d: %s..%s", i, begin.Format(time.RFC3339Nano), time.Now().Format(time.RFC3339Nano))
		if err != nil {
			return domain.Overhead{}, fmt.Errorf("pair %d: %w", i, err)
		}
		all = append(all, o.Runs...)
	}
	return domain.NewOverhead(all), nil
}

// measureSaved は、1回の測定で runs 組を測り、保存したトレースから重さを読み直して返す。
func measureSaved(meter *usecase.OverheadMeter, store port.TraceStore, name string, runs int) (domain.Overhead, error) {
	tr, err := meter.Measure(context.Background(), usecase.OverheadRequest{Name: name, Runs: runs, Object: deployment})
	if err != nil {
		return domain.Overhead{}, err
	}
	log.Printf("trace %q", tr.ID)
	saved, err := store.Get(context.Background(), tr.ID)
	if err != nil {
		return domain.Overhead{}, err
	}
	if saved.Result == nil || saved.Result.Overhead == nil {
		return domain.Overhead{}, fmt.Errorf("saved trace %s has no overhead", tr.ID)
	}
	return *saved.Result.Overhead, nil
}

// deployment は、測るときに送る Deployment を、名前を n にして返す。
func deployment(n string) (domain.Object, error) {
	return domain.Object{
		GVK:       domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
		Namespace: "default", Name: n,
		Manifest: []byte(strings.ReplaceAll(manifest, "NAME", n)),
	}, nil
}

func printOverhead(o domain.Overhead) {
	s, ok := o.GapSummary()
	fmt.Printf("runs %d, with %s, without %s\n", len(o.Runs), o.WithTracing, o.WithoutTracing)
	fmt.Printf("gap median %s, q1 %s, q3 %s, median95 %s..%s (%v), summary %v\n", s.Median, s.Q1, s.Q3, s.MedianLow, s.MedianHigh, s.HasMedianRange, ok)
	for i, r := range o.Runs {
		fmt.Printf("%d\t%s\t%s\t%s\n", i+1, r.WithoutTracing, r.WithTracing, r.Gap())
	}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
