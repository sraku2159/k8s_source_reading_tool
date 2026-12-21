// trace-size は、トレースの保存先（tracestore/file）のトレース1本がディスクでどれだけの大きさかを測る
// （docs/decisions/0029-source-edit-versions.md の「古い版のトレースを消す決まり」で、消すまでの日数を決めるため）。
//
//	go run ./experiments/trace-size measure <トレースの保存先>   保存先のトレースごとの大きさを出す（Mac の作業用のディレクトリの traces/ など）
//	go run ./experiments/trace-size synth <空のディレクトリ>     作ったトレースを1本書いてから、その大きさを出す
//
// synth のトレースは、実験の記録 0018 の Deployment の送信（209 ステップ）に合わせ、各ステップは観測した関数の
// フレームの値（引数とローカル変数を4つずつ、それぞれ子を3つ）と、15段のスタックの関数名と位置を持つ。そのうち 7 回は
// 詳しく記録する関数で、15段すべてのフレームの値を持つ（実験の記録 0024 の syncDeployment に当たる回数）。
package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: trace-size measure|synth <dir>")
		os.Exit(2)
	}
	root, err := filepath.Abs(os.Args[2])
	if err == nil && os.Args[1] == "synth" {
		err = synth(root)
	}
	if err == nil {
		err = measure(root)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// measure は、root の下のトレースのディレクトリごとに、ファイルごとの大きさと合計を出す。
func measure(root string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	var totals []int64
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		sizes := map[string]int64{}
		var total int64
		err := filepath.WalkDir(filepath.Join(root, e.Name()), func(_ string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			sizes[d.Name()] += info.Size()
			total += info.Size()
			return nil
		})
		if err != nil {
			return err
		}
		totals = append(totals, total)
		fmt.Printf("%s total=%d", e.Name(), total)
		for _, name := range slices.Sorted(func(yield func(string) bool) {
			for k := range sizes {
				if !yield(k) {
					return
				}
			}
		}) {
			fmt.Printf(" %s=%d", name, sizes[name])
		}
		fmt.Println()
	}
	if len(totals) > 0 {
		slices.Sort(totals)
		fmt.Printf("traces=%d median=%d max=%d\n", len(totals), totals[len(totals)/2], totals[len(totals)-1])
	}
	return nil
}

// synth は、root にトレースを1本書く。
func synth(root string) error {
	ctx := context.Background()
	s, err := file.New(root)
	if err != nil {
		return err
	}
	start := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	id, err := s.Create(ctx, domain.TraceHeader{
		Object:    domain.SubmittedObject{GVK: domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, Name: "nginx", Namespace: "default"},
		Source:    domain.ResolvedSource{Commit: strings.Repeat("a", 40)},
		StartedAt: start,
	})
	if err != nil {
		return err
	}
	const steps, depth, detailed = 209, 15, 7
	for i := range steps {
		step := domain.Step{
			ID:        domain.StepID(fmt.Sprintf("step-%04d", i)),
			Probe:     "kcm-sync-deployment",
			Component: "kube-controller-manager",
			Kind:      "entry",
			Function:  "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
			Goroutine: domain.GoroutineID(1000 + i),
			Time:      start.Add(time.Duration(i) * time.Millisecond),
			Keys:      []domain.CorrelationKey{{Kind: "object", Value: "apps/v1/Deployment/default/nginx"}},
		}
		values := domain.StepValues{}
		for f := range depth {
			step.Stack = append(step.Stack, domain.Frame{
				Function: fmt.Sprintf("k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).frame%02d", f),
				File:     fmt.Sprintf("pkg/controller/deployment/deployment_controller_%02d.go", f),
				Line:     100 + f,
			})
			fv := domain.FrameValues{}
			if f == 0 || i < detailed {
				fv = frameValues()
			}
			values.Frames = append(values.Frames, fv)
		}
		if err := s.AppendStep(ctx, id, step, values); err != nil {
			return err
		}
	}
	return s.Finish(ctx, id, domain.TraceResult{FinishedAt: start.Add(time.Second)})
}

func frameValues() domain.FrameValues {
	vars := func(prefix string) []domain.Value {
		var out []domain.Value
		for v := range 4 {
			val := domain.Value{Name: fmt.Sprintf("%s%d", prefix, v), Type: "*k8s.io/api/apps/v1.Deployment", Text: "*{TypeMeta: {...}, ObjectMeta: {Name: \"nginx\", Namespace: \"default\"}}", Ref: "ref-123456"}
			for c := range 3 {
				val.Children = append(val.Children, domain.Value{Name: fmt.Sprintf("field%d", c), Type: "string", Text: "\"nginx-deployment-5d59d67564\""})
			}
			out = append(out, val)
		}
		return out
	}
	return domain.FrameValues{Args: vars("arg"), Locals: vars("local")}
}
