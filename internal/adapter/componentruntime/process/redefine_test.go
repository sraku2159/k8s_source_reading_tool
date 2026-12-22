//go:build linux

package process_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// oneComponent は、def だけを返すカタログ。def は、テストの中で動いていないあいだに替える。
type oneComponent struct{ def domain.ComponentDefinition }

func (c *oneComponent) List(context.Context) ([]domain.ComponentDefinition, error) {
	return []domain.ComponentDefinition{c.def}, nil
}

func (c *oneComponent) Get(context.Context, domain.ComponentName) (domain.ComponentDefinition, error) {
	return c.def, nil
}

// 定義が変わったら、動いているプロセスはそのままで、次の起動から新しい引数を使う（外の定義の読み直し、#828）。
func TestStartUsesTheCurrentDefinition(t *testing.T) {
	ctx := testContext(t)
	catalog := &oneComponent{def: definition(t, good, "--first")}
	r, err := process.New(process.Config{Dir: t.TempDir(), Catalog: catalog})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	must(t, r.Build(ctx, good, plan(good, goodSource(t)), domain.Settings{}), "Build")
	args := func() []string {
		t.Helper()
		p, err := r.Start(ctx, good)
		must(t, err, "Start")
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", p.PID))
		must(t, err, "read cmdline")
		return strings.Split(string(b), "\x00")
	}
	if got := args(); !slices.Contains(got, "--first") {
		t.Errorf("args = %q, want --first", got)
	}
	catalog.def = definition(t, good, "--second")
	if got := args(); !slices.Contains(got, "--first") {
		t.Errorf("args of the running process = %q, want --first still", got)
	}
	must(t, r.Stop(ctx, good), "Stop")
	if got := args(); !slices.Contains(got, "--second") || slices.Contains(got, "--first") {
		t.Errorf("args after a restart = %q, want --second instead of --first", got)
	}
}
