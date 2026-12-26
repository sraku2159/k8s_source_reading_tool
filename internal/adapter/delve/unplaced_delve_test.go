//go:build linux && (delve_v1_26 || delve_v1_27 || delve_old)

// 置けないブレークポイントの理由を、文ではなく domain のエラーで見分けられることを、本物の Delve で確かめる。
// 動かし方は contract_delve_test.go と同じ。
package delve_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestSetBreakpointSaysWhyItCannotBePlaced(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	tg := startTarget(t)
	tg.send(t, "ready")
	dlv := dlvPath(t)
	s, err := delve.NewDebugger(delve.Config{
		Launcher: func(string) []string { return []string{dlv} }, SocketParent: t.TempDir(), StartTimeout: time.Minute,
	}).Attach(ctx, tg.process)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Detach(context.WithoutCancel(ctx)) })
	placed, err := s.SetBreakpoint(ctx, domain.Location{Function: probeFunction})
	if err != nil {
		t.Fatalf("a function that exists: %v", err)
	}
	if placed.ID == "" {
		t.Fatal("a function that exists has no ID")
	}

	cases := map[string]struct {
		loc  domain.Location
		want error
	}{
		"function": {domain.Location{Function: "main.noSuchFunction"}, domain.ErrFunctionNotInBinary},
		"method":   {domain.Location{Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).noSuchFunction"}, domain.ErrFunctionNotInBinary},
		"file":     {domain.Location{File: "no/such/file.go", Line: 10}, domain.ErrFileNotInBinary},
		"line":     {domain.Location{File: targetFile, Line: 100000}, domain.ErrLineNotInBinary},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := s.SetBreakpoint(ctx, c.loc); !errors.Is(err, c.want) {
				t.Errorf("SetBreakpoint(%+v) error = %v, want %v", c.loc, err, c.want)
			}
		})
	}
}
