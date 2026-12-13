//go:build experiment

// 実験（#396）: 追跡の重さの測定を、本物の kube-apiserver に対して、記録のユースケース（usecase.Tracing）ごと通して
// 流す。追跡の方式だけ偽物（ステップを出さない）にして、測定が記録の上限（DefaultMaxDuration）や静かな時間で
// 途中で切れないかと、保存したトレースに組ごとの値が入るかを確かめる。
//
//	go run -tags experiment ./experiments/overhead-e2e -kubeconfig K -runs 15 -out DIR
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/fake"
	eventfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kubernetes"
	objectidentifierfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectidentifier/fake"
	probecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	tracestorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// staticTargets は、追跡する（偽の）プロセスを1つ返す TargetSource。
type staticTargets struct{}

func (staticTargets) Targets() []usecase.Target {
	return []usecase.Target{{Process: domain.Process{Component: "kube-apiserver", PID: 1}}}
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
	flag.Parse()

	cfg := kubernetes.Config{Kubeconfig: *kubeconfig}
	sub, err := kubernetes.NewSubmitter(cfg)
	must(err)
	watcher, err := kubernetes.NewObjectWatcher(cfg)
	must(err)
	store, err := tracestorefile.New(*out)
	must(err)
	recorder, err := usecase.NewRecorder(usecase.RecorderConfig{
		Tracer:  tracerfake.New(domain.Process{Component: "kube-apiserver", PID: 1}),
		Probes:  probecatalogfake.New(domain.Probe{ID: "handler", Component: "kube-apiserver", Function: "k8s.io/apiserver/pkg/endpoints/handlers.createHandler"}),
		Rules:   []port.CorrelationRule{fake.Rule{RuleName: "key", Kind: domain.KeyWorkqueueKey, Field: "key"}},
		Store:   store,
		Objects: objectidentifierfake.Identifier{},
		Events:  eventfake.New(),
	})
	must(err)
	tracing, err := usecase.NewTracing(usecase.TracingConfig{
		Recorder: recorder,
		Targets:  staticTargets{},
		OnStop: func(r usecase.StopResult) {
			log.Printf("recording %s stopped: reason %s, err %v", r.ID, r.Reason, r.Err)
		},
	})
	must(err)
	meter, err := usecase.NewOverheadMeter(usecase.OverheadConfig{Submitter: sub, Watcher: watcher, Recording: tracing})
	must(err)

	start := time.Now()
	tr, err := meter.Measure(context.Background(), usecase.OverheadRequest{
		Name: *name, Runs: *runs,
		Object: func(n string) (domain.Object, error) {
			return domain.Object{
				GVK:       domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
				Namespace: "default", Name: n,
				Manifest: []byte(strings.ReplaceAll(manifest, "NAME", n)),
			}, nil
		},
	})
	log.Printf("measure took %s, trace %q, err %v", time.Since(start).Round(time.Second), tr.ID, err)
	if err != nil {
		return
	}
	saved, err := store.Get(context.Background(), tr.ID)
	must(err)
	if saved.Result == nil || saved.Result.Overhead == nil {
		log.Fatalf("saved trace has no overhead")
	}
	o := saved.Result.Overhead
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
