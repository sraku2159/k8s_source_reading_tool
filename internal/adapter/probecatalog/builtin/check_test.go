package builtin_test

import (
	"slices"
	"testing"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 足した定義を参照先のソースで確かめる。ないと言い切れないものには、理由を付けない。
func TestCheck(t *testing.T) {
	const (
		pkg  = "k8s.io/kubernetes/pkg/controller/deployment."
		sync = pkg + "(*DeploymentController).syncDeployment"
		file = "pkg/controller/deployment/deployment_controller.go"
	)
	c := newCatalog(t)
	dirty := kubernetesV1_36_0
	dirty.Dirty = true
	extract := func(expr string) []domain.Extraction { return []domain.Extraction{{Name: "v", Expr: expr}} }
	probes := probesFor(t, componentbuiltin.KubeControllerManager, kubernetesV1_36_0)
	line := probes[slices.IndexFunc(probes, func(p domain.Probe) bool { return p.Point() == domain.ProbeLine })]
	for name, tc := range map[string]struct {
		src       domain.ResolvedSource
		probe     domain.Probe
		want      domain.UnplacedReason
		variables []string
	}{
		"declared method":            {kubernetesV1_36_0, domain.Probe{Function: sync, Extract: extract("key")}, "", nil},
		"no such method":             {kubernetesV1_36_0, domain.Probe{Function: pkg + "(*DeploymentController).syncDeploymentt"}, domain.UnplacedFunctionMissing, nil},
		"no such function":           {kubernetesV1_36_0, domain.Probe{Function: pkg + "noSuchFunction"}, domain.UnplacedFunctionMissing, nil},
		"no such package":            {kubernetesV1_36_0, domain.Probe{Function: "k8s.io/kubernetes/pkg/controller/deploymentt.F"}, domain.UnplacedFunctionMissing, nil},
		"no such variable":           {kubernetesV1_36_0, domain.Probe{Function: sync, Extract: extract("kye")}, domain.UnplacedVariableMissing, []string{"kye"}},
		"variable in the condition":  {kubernetesV1_36_0, domain.Probe{Function: sync, Condition: `kye == "a"`}, domain.UnplacedVariableMissing, []string{"kye"}},
		"function literal":           {kubernetesV1_36_0, domain.Probe{Function: sync + ".func1"}, "", nil},
		"literal in a function":      {kubernetesV1_36_0, domain.Probe{Function: pkg + "NewDeploymentController.func1"}, "", nil},
		"standard library":           {kubernetesV1_36_0, domain.Probe{Function: "net/http.(*Server).Serve"}, "", nil},
		"another module of k8s.io":   {kubernetesV1_36_0, domain.Probe{Function: "k8s.io/klog/v2.Info"}, "", nil},
		"method of an embedded type": {kubernetesV1_36_0, domain.Probe{Function: "k8s.io/client-go/util/workqueue.(*delayingType[string]).Add"}, "", nil},
		"type arguments":             {kubernetesV1_36_0, domain.Probe{Function: "k8s.io/client-go/util/workqueue.(*Typed[k8s.io/api/core/v1.Pod]).Add"}, "", nil},
		"local at the return":        {kubernetesV1_36_0, domain.Probe{Function: sync, Return: true, Extract: extract("namespace")}, "", nil},
		"no variable at the return":  {kubernetesV1_36_0, domain.Probe{Function: sync, Return: true, Extract: extract("nmespace")}, domain.UnplacedVariableMissing, []string{"nmespace"}},
		"local at the entry":         {kubernetesV1_36_0, domain.Probe{Function: sync, Extract: extract("namespace")}, domain.UnplacedVariableMissing, []string{"namespace"}},
		"vendored package name":      {kubernetesV1_36_0, domain.Probe{Function: "k8s.io/kubernetes/vendor/k8s.io/client-go/util/workqueue.(*Typed[string]).Add"}, "", nil},
		"line in the function":       {kubernetesV1_36_0, line, "", nil},
		"line outside the function":  {kubernetesV1_36_0, domain.Probe{Function: sync, File: file, Line: 1}, domain.UnplacedLineNotFound, nil},
		"no such file":               {kubernetesV1_36_0, domain.Probe{Function: sync, File: "pkg/no/such.go", Line: 10}, domain.UnplacedFileMissing, nil},
		"file under vendor":          {kubernetesV1_36_0, domain.Probe{Function: sync, File: "vendor/k8s.io/a.go", Line: 10}, "", nil},
		"no commit":                  {domain.ResolvedSource{}, domain.Probe{Function: pkg + "noSuchFunction"}, "", nil},
		"dirty work tree":            {dirty, domain.Probe{Function: pkg + "noSuchFunction"}, "", nil},
		"unreadable source":          {unknownCommit, domain.Probe{Function: pkg + "noSuchFunction"}, "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			tc.probe.ID = "mine"
			u, bad, err := c.Check(t.Context(), tc.probe, tc.src)
			if err != nil {
				t.Fatal(err)
			}
			if bad != (tc.want != "") || u.Reason != tc.want || !slices.Equal(u.Variables, tc.variables) {
				t.Errorf("Check(%s) = %q %v (%v), want %q %v", tc.probe.Function, u.Reason, u.Variables, bad, tc.want, tc.variables)
			}
		})
	}
}
