//go:build integration

// このテストは、参照先からビルドした実際のバイナリの --help を読む。通常の go test（mise run test）では動かない。
//
// 動かし方（バイナリは先にビルドしておく。Kubernetes は internal/adapter/builder/kubernetes の、etcd は
// internal/adapter/builder/etcd の結合テストの手順でビルドできる）:
//
//	KAIDOKU_HELP_BINARIES='kube-apiserver=/abs/kubernetes/_output/bin/kube-apiserver,etcd=/abs/etcd/bin/etcd' \
//	  go test -tags integration -count=1 -v ./internal/adapter/flagdocsource/help/
//
// コンポーネントごとに、バイナリの絶対パスを書く。環境変数がなければ skip する。
package help_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdocsource/help"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContractRealBinaries(t *testing.T) {
	spec := os.Getenv("KAIDOKU_HELP_BINARIES")
	if spec == "" {
		t.Skip("KAIDOKU_HELP_BINARIES is not set")
	}
	for _, item := range strings.Split(spec, ",") {
		component, binary, ok := strings.Cut(item, "=")
		if !ok {
			t.Fatalf("bad KAIDOKU_HELP_BINARIES item %q", item)
		}
		t.Run(component, func(t *testing.T) {
			contract.RunFlagDocSource(t, func(t *testing.T) contract.FlagDocSourceFixture {
				s, err := help.New(help.PlannerFunc(func(context.Context, domain.ComponentName, domain.ResolvedSource) (domain.BuildPlan, error) {
					return domain.BuildPlan{Binary: binary}, nil
				}), nil)
				if err != nil {
					t.Fatal(err)
				}
				return contract.FlagDocSourceFixture{Source: s, Component: domain.ComponentName(component)}
			})
		})
	}
}
