//go:build experiment

// 実験（#396）: usecase.OverheadMeter が watch で測る「送信から処理が落ち着くまで」の時間が、kube-apiserver の
// audit の時刻で測った時間（0004/0015 の測り方）とどれだけずれ、そのずれがどれだけ揺れるかを確かめる。
//
//	go run -tags experiment ./experiments/watch-settle -kubeconfig K -pairs 15 -out results/runs.tsv
//
// 1組ごとに OverheadMeter.Measure を1組（Runs 1）で呼び、名前だけ違う replicas 3 の Deployment を2つ
// （untraced-1-watchsettle-<i> と watchsettle-<i>）順に作成して測る。追跡はしない（Recording は時間を受け取る
// だけの偽物）。audit の時刻との比べは analyze.py で行う。
//
// results/ のデータは、この形にする前の版（1回の呼び出しで2つのオブジェクトを受け取り、名前は watchsettle-u-<i> と
// watchsettle-t-<i>、どちらも消さない）で取った。今の形ではまだ流していない（docs/experiments/0020）。
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	kubesubmitter "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/kubernetes"
	kubewatcher "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectwatcher/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// recordingStub は、OverheadMeter が渡す時間を受け取るだけの OverheadRecording。
type recordingStub struct{ overhead domain.Overhead }

func (r *recordingStub) Current() (domain.TraceID, bool) { return "", false }
func (r *recordingStub) StartHeld(context.Context, domain.TraceHeader) (domain.TraceID, error) {
	return "stub", nil
}
func (r *recordingStub) SetOverhead(_ domain.TraceID, o domain.Overhead) error {
	r.overhead = o
	return nil
}
func (r *recordingStub) Stop(context.Context) (domain.Trace, error) { return domain.Trace{}, nil }

const manifest = `apiVersion: apps/v1
kind: Deployment
metadata: {name: NAME, namespace: default}
spec:
  replicas: 3
  selector: {matchLabels: {app: NAME}}
  template:
    metadata: {labels: {app: NAME}}
    spec: {containers: [{name: c, image: registry.k8s.io/pause:3.10}]}
`

func deployment(name string) domain.Object {
	return domain.Object{
		GVK:       domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
		Namespace: "default", Name: name,
		Manifest: []byte(strings.ReplaceAll(manifest, "NAME", name)),
	}
}

func main() {
	kubeconfig := flag.String("kubeconfig", "", "kubeconfig")
	pairs := flag.Int("pairs", 15, "組の数")
	warm := flag.Int("warm", 2, "慣らしの組の数（結果に残さない）")
	out := flag.String("out", "runs.tsv", "結果")
	flag.Parse()
	cfg := kubesubmitter.Config{Kubeconfig: *kubeconfig}
	sub, err := kubesubmitter.NewSubmitter(cfg)
	if err != nil {
		log.Fatal(err)
	}
	w, err := kubewatcher.NewObjectWatcher(cfg)
	if err != nil {
		log.Fatal(err)
	}
	rec := &recordingStub{}
	m, err := usecase.NewOverheadMeter(usecase.OverheadConfig{Submitter: sub, Watcher: w, Recording: rec})
	if err != nil {
		log.Fatal(err)
	}
	f, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	fmt.Fprintln(f, "pair\tname\twatch_ms")
	ctx := context.Background()
	for i := 1; i <= *warm+*pairs; i++ {
		name := fmt.Sprintf("watchsettle-%d", i)
		req := usecase.OverheadRequest{Name: name, Runs: 1, Object: func(n string) (domain.Object, error) { return deployment(n), nil }}
		if _, err := m.Measure(ctx, req); err != nil {
			log.Fatalf("pair %d: %v", i, err)
		}
		run := rec.overhead.Runs[0]
		ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
		log.Printf("pair %d: without %.1fms, with %.1fms", i, ms(run.WithoutTracing), ms(run.WithTracing))
		if i > *warm {
			fmt.Fprintf(f, "%d\t%s\t%.3f\n", i, usecase.UntracedName(1, name), ms(run.WithoutTracing))
			fmt.Fprintf(f, "%d\t%s\t%.3f\n", i, usecase.TracedName(1, name), ms(run.WithTracing))
		}
	}
}
