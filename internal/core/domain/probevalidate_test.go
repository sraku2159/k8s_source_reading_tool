package domain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestValidateFunctionSymbol(t *testing.T) {
	for _, s := range []string{
		"k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
		"k8s.io/client-go/util/workqueue.(*Typed[...]).Add",
		"go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).apply.func1",
		"example.com/a%2eb.F",
		"main.main",
		"pkg.Map[go.shape.string,go.shape.int]",
		"日本.関数",
	} {
		if err := domain.ValidateFunctionSymbol(s); err != nil {
			t.Errorf("ValidateFunctionSymbol(%q) = %v, want nil", s, err)
		}
	}
	for _, s := range []string{
		"", "main.main extra", "main.go:12", "main.main+4", "a\"b", "a'b", "a\nb", "a\x00b", "a;b", "a\\b", "\xff",
		strings.Repeat("a", domain.MaxSymbolLen+1),
	} {
		if err := domain.ValidateFunctionSymbol(s); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("ValidateFunctionSymbol(%q) = %v, want ErrInvalidArgument", s, err)
		}
	}
}

func TestProbeValidate(t *testing.T) {
	ok := domain.Probe{
		ID: "added", Component: "kube-controller-manager", Function: "pkg.(*T).F", Detail: domain.DetailStep,
		Extract: []domain.Extraction{{Name: "key", Expr: "key"}}, StepKind: "custom",
	}
	if err := ok.Validate(); err != nil {
		t.Fatalf("Validate(%+v) = %v", ok, err)
	}
	line := ok
	line.File, line.Line = "pkg/controller/deployment/deployment_controller.go", 600
	if err := line.Validate(); err != nil {
		t.Errorf("Validate of a line probe = %v", err)
	}
	for name, mod := range map[string]func(*domain.Probe){
		"no id":         func(p *domain.Probe) { p.ID = "" },
		"no component":  func(p *domain.Probe) { p.Component = "" },
		"no step kind":  func(p *domain.Probe) { p.StepKind = "" },
		"no detail":     func(p *domain.Probe) { p.Detail = "" },
		"bad symbol":    func(p *domain.Probe) { p.Function = "main.go:12" },
		"line only":     func(p *domain.Probe) { p.Line = 3 },
		"line + return": func(p *domain.Probe) { p.File, p.Line, p.Return = "a.go", 3, true },
		"bad expr":      func(p *domain.Probe) { p.Extract = []domain.Extraction{{Name: "x", Expr: "f()"}} },
		"bad condition": func(p *domain.Probe) { p.Condition = "m[\"a\"] == 1" },
	} {
		p := ok
		mod(&p)
		if err := p.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: Validate = %v, want ErrInvalidArgument", name, err)
		}
	}
}
