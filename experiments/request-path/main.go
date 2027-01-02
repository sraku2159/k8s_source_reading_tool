//go:build experiment && linux

// 実験: 動いているコンポーネントに組み込みの観測する箇所を本物の eBPF で置き、コマンドを1つ流して、記録のユースケース
// （usecase.Recorder）が関連付けて絞ったトレースを、処理の流れの順に書き出す。kube-apiserver が要求を受け取ってから etcd に書く
// までのステップが、送信したデータの処理として残るかを見る。root で動かす。
//
//	go run -tags experiment ./experiments/request-path -k8s <ソース> -etcd <ソース> [-object default/web] [-skip a,b] -out trace.json -- <コマンド>
//	go run -tags experiment ./experiments/request-path -node -kubeconfig K    Node の模擬を動かし続ける
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	rulebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/binary"
	nodekube "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/nodesimulator/kubernetes"
	identifierbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectidentifier/builtin"
	probebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/builtin"
	gitbrowser "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	tracestorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// components は、追跡するコンポーネントと、そのプロセスの名前（/proc/<pid>/comm。15文字で切れる）。
var components = map[string]domain.ComponentName{
	"etcd": "etcd", "kube-apiserver": "kube-apiserver", "kube-controller": "kube-controller-manager", "kube-scheduler": "kube-scheduler",
}

// without は、skip の定義を除いた ProbeCatalog（観測する箇所を足す前と比べるため）。
type without struct {
	port.ProbeCatalog
	skip []string
}

func (w without) ProbesFor(ctx context.Context, c domain.ComponentName, src domain.ResolvedSource) ([]domain.Probe, error) {
	ps, err := w.ProbeCatalog.ProbesFor(ctx, c, src)
	return slices.DeleteFunc(ps, func(p domain.Probe) bool { return slices.Contains(w.skip, string(p.ID)) }), err
}

// row は、書き出すステップ。class は、関係する（空）、uncorrelated（関連付けられなかった処理）、unrelated（関係しない処理）。
type row struct {
	ID, Component, Probe, Kind, Function, Class string
	Goroutine                                   int64
	Time                                        time.Time
	Extracted                                   map[string]string
	From                                        []string
}

func main() {
	k8s := flag.String("k8s", "", "Kubernetes のソースの git の作業ツリー")
	etcd := flag.String("etcd", "", "etcd のソースの git の作業ツリー")
	object := flag.String("object", "", "送信するオブジェクト（名前空間/名前）。空なら、最初に作られたものを基準にする")
	skip := flag.String("skip", "", "置かない観測する箇所の ID（, 区切り）")
	settle := flag.Duration("settle", 4*time.Second, "コマンドのあと、記録を終えるまで待つ時間")
	out := flag.String("out", "trace.json", "書き出す先")
	node := flag.Bool("node", false, "Node の模擬を動かし続ける")
	kubeconfig := flag.String("kubeconfig", "", "-node の kubeconfig")
	flag.Parse()
	ctx := context.Background()
	if *node {
		keepNode(ctx, *kubeconfig)
		return
	}

	dir, err := os.MkdirTemp("", "request-path")
	must(err)
	defer os.RemoveAll(dir)
	files, err := gitbrowser.New(dir)
	must(err)
	probes, err := probebuiltin.New(files)
	must(err)
	rules, err := rulebuiltin.Rules()
	must(err)
	store, err := tracestorefile.New(filepath.Join(dir, "traces"))
	must(err)
	targets := targets(*k8s, *etcd)
	facts, err := binary.New(func(_ context.Context, t domain.FactTarget) (string, error) {
		i := slices.IndexFunc(targets, func(x usecase.Target) bool { return x.Process.Component == t.Component })
		if i < 0 {
			return "", domain.ErrNotFound
		}
		return fmt.Sprintf("/proc/%d/exe", targets[i].Process.PID), nil
	})
	must(err)
	collector, err := usecase.NewFactCollector(facts)
	must(err)
	recorder, err := usecase.NewRecorder(usecase.RecorderConfig{
		Tracer: ebpf.NewTracer(ebpf.Config{}), Probes: without{probes, strings.Split(*skip, ",")}, Facts: collector, Rules: rules, Store: store,
		Objects: identifierbuiltin.Identifier{}, OnError: func(err error) { log.Print(err) },
	})
	must(err)
	header := domain.TraceHeader{}
	if ns, name, ok := strings.Cut(*object, "/"); ok {
		header.Object = domain.SubmittedObject{Namespace: ns, Name: name}
	}
	rec, err := recorder.Start(ctx, header, targets)
	must(err)
	log.Print("recording")
	cmd := exec.Command(flag.Arg(0), flag.Args()[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		log.Printf("command: %v", err)
	}
	time.Sleep(*settle)
	tr, err := rec.Stop(ctx)
	must(err)
	rows := rowsOf(tr.InFlowOrder())
	b, err := json.MarshalIndent(rows, "", " ")
	must(err)
	must(os.WriteFile(*out, b, 0o644))
	lost := 0
	for _, l := range tr.Losses {
		lost += l.Lost.Count
	}
	log.Printf("steps %d, lost %d, origin %+v, missing %v, unplaced %v", len(rows), lost, tr.Result.Origin, tr.Header.MissingValues, tr.Header.Unplaced)
}

// rowsOf は、トレースのステップを書き出す形にする。
func rowsOf(tr domain.Trace) []row {
	from := map[domain.StepID][]string{}
	for _, l := range tr.Result.Links {
		from[l.To] = append(from[l.To], string(l.From))
	}
	var out []row
	for _, s := range tr.Steps {
		r := row{ID: string(s.ID), Component: string(s.Component), Probe: string(s.Probe), Kind: s.Kind, Function: s.Function,
			Goroutine: int64(s.Goroutine), Time: s.Time, Extracted: s.Extracted, From: from[s.ID]}
		if slices.Contains(tr.Result.Uncorrelated, s.ID) {
			r.Class = "uncorrelated"
		} else if slices.Contains(tr.Result.Unrelated, s.ID) {
			r.Class = "unrelated"
		}
		out = append(out, r)
	}
	return out
}

// targets は、/proc から components のプロセスを探して返す。
func targets(k8s, etcd string) []usecase.Target {
	comms, err := filepath.Glob("/proc/[0-9]*/comm")
	must(err)
	var out []usecase.Target
	for _, f := range comms {
		comm, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		c, ok := components[strings.TrimSpace(string(comm))]
		if !ok {
			continue
		}
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(f)))
		must(err)
		tree := k8s
		if c == "etcd" {
			tree = etcd
		}
		head, err := exec.Command("git", "-C", tree, "rev-parse", "HEAD").Output()
		must(err)
		out = append(out, usecase.Target{Process: domain.Process{Component: c, PID: pid},
			Source: domain.ResolvedSource{Commit: strings.TrimSpace(string(head)), WorkTree: tree}})
	}
	return out
}

func keepNode(ctx context.Context, kubeconfig string) {
	sim, err := nodekube.NewNodeSimulator(nodekube.NodeSimulatorConfig{Config: nodekube.Config{Kubeconfig: kubeconfig}})
	must(err)
	for {
		if err := sim.Sync(ctx); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		time.Sleep(10 * time.Second)
	}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
