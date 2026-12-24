package usecasetest_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/extracted"
	netfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/netobserver/fake"
	identifierbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectidentifier/builtin"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const (
	fnNewAttributes  = "k8s.io/apiserver/pkg/admission.NewAttributesRecord"
	fnEtcdPut        = "go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut"
	fnEndpointRules  = "k8s.io/kubernetes/pkg/proxy/iptables.(*Proxier).writeServiceToEndpointRules"
	kubectlUser      = "system:admin"
	apiserverUser    = "system:apiserver"
	controllerUser   = "system:kube-controller-manager"
	requesterProbeID = "apiserver-create-requester"
)

// kubectlProbes は、kubectl で作ったオブジェクトを追うのに使う定義（組み込みの定義のうち、作成と kube-proxy の書き込み）。
func kubectlProbes() []domain.Probe {
	names := func(names ...string) []domain.Extraction {
		var out []domain.Extraction
		for _, n := range names {
			out = append(out, domain.Extraction{Name: n, Expr: n})
		}
		return out
	}
	return []domain.Probe{
		{
			ID: requesterProbeID, Component: kcm, Function: fnNewAttributes, Detail: domain.DetailStep, StepKind: requesterProbeID,
			CarryTo: builtin.ProbeAPIServerEtcdWrite, Extract: names(extracted.Requester),
		},
		{
			ID: builtin.ProbeAPIServerEtcdWrite, Component: kcm, Function: fnEtcdPut, Return: true, Detail: domain.DetailStep, StepKind: "etcd-write",
			Extract: names(extracted.Key, extracted.Succeeded, extracted.ExpectedRevision),
		},
		{
			ID: builtin.ProbeKubeProxyIPTablesEndpointRules, Component: kcm, Function: fnEndpointRules, Detail: domain.DetailStep, StepKind: "rules",
			Extract: names(extracted.ServicePort, "clusterIPLen", "clusterIP0", "clusterIP1", "clusterIP2", "clusterIP3", "port", "protocol"),
		},
	}
}

// createdBy は、ユーザー user の要求で key を作る呼び出し。要求したユーザーを読む関数と、etcd への書き込みは、要求ごとの同じ
// goroutine g で続けて呼ばれる。
func createdBy(user string, g domain.GoroutineID, key string) []tracerfake.Call {
	return []tracerfake.Call{
		{Function: fnNewAttributes, Goroutine: g, Extracted: map[string]string{extracted.Requester: user}},
		{Function: fnEtcdPut, Goroutine: g, Extracted: map[string]string{
			extracted.Key: key, extracted.Succeeded: "true", extracted.ExpectedRevision: "0",
		}},
	}
}

// endpointRules は、ClusterIP が 10.96.0.last の Service のルールを kube-proxy が書く呼び出し。
func endpointRules(servicePort string, last int) tracerfake.Call {
	return tracerfake.Call{Function: fnEndpointRules, Goroutine: 90, Extracted: map[string]string{
		extracted.ServicePort: servicePort, "clusterIPLen": "4", "clusterIP0": "10", "clusterIP1": "96", "clusterIP2": "0",
		"clusterIP3": strconv.Itoa(last), "port": "80", "protocol": "TCP",
	}}
}

// originOf は、関係する処理に分ける基準にしたオブジェクト（名前空間/名前）を返す。基準のステップが、そのオブジェクトの書き込みで
// あることも確かめる。
func originOf(t *testing.T, tr domain.Trace) string {
	t.Helper()
	o := tr.Result.Origin
	if o == nil {
		return ""
	}
	name := o.Namespace + "/" + o.Name
	i := slices.IndexFunc(tr.Steps, func(s domain.Step) bool { return s.ID == o.Step })
	if i < 0 || !strings.HasSuffix(tr.Steps[i].Extracted[extracted.Key], "/"+name) {
		t.Errorf("origin %+v is not the step that wrote %s", o, name)
	}
	return name
}

// TestRecordNarrowsFromTheObjectKubectlCreated は、送信を待たずに始めた記録を、kubectl で作ったオブジェクトを基準に絞ることを
// 確かめる（0016）。Service の作成では、kube-apiserver が ClusterIP を表す IPAddress を先に作るが、それは基準にしない。kube-proxy が
// 書いたその Service のルールと、Service へのアクセスも関係する処理になる。
func TestRecordNarrowsFromTheObjectKubectlCreated(t *testing.T) {
	const ipAddress = "/registry/ipaddresses/10.96.0.100"
	for _, tc := range []struct {
		name  string
		calls []tracerfake.Call
		// wantOrigin は、基準にしたオブジェクト（名前空間/名前）。基準がなければ空。
		wantOrigin string
		// wantUnrelated は、関係しないとしたステップの、取り出した key か servicePort。
		wantUnrelated []string
		// wantAccess は、10.96.0.100 へのアクセスを関係するものにするか。
		wantAccess bool
	}{
		{
			"service with a cluster IP",
			slices.Concat(
				createdBy(apiserverUser, 40, ipAddress), createdBy(kubectlUser, 41, "/registry/services/specs/default/web"),
				createdBy(controllerUser, 42, "/registry/services/endpoints/default/web"),
				[]tracerfake.Call{endpointRules("default/other:http", 7), endpointRules("default/web:http", 100)},
			),
			"default/web",
			[]string{ipAddress, "default/other:http"},
			true,
		},
		{
			"headless service",
			slices.Concat(
				createdBy(kubectlUser, 41, "/registry/services/specs/default/web"), createdBy(controllerUser, 42, "/registry/services/endpoints/default/web"),
				[]tracerfake.Call{endpointRules("default/other:http", 7)},
			),
			"default/web",
			[]string{"default/other:http"},
			false,
		},
		{
			// 同じ名前の Service のルールとアクセスは、名前だけでは関係させない。
			"deployment",
			slices.Concat(
				createdBy(kubectlUser, 41, "/registry/deployments/default/web"), createdBy(controllerUser, 42, "/registry/replicasets/default/web-7c9f"),
				[]tracerfake.Call{endpointRules("default/web:http", 100)},
			),
			"default/web",
			[]string{"default/web:http"},
			false,
		},
		{
			"endpoints",
			slices.Concat(createdBy(kubectlUser, 41, "/registry/services/endpoints/default/db"), createdBy(controllerUser, 42, "/registry/configmaps/default/other")),
			"default/db",
			[]string{"/registry/configmaps/default/other"},
			false,
		},
		{
			// Deployment を更新したときなど、controller が作ったものしかなければ、それを基準にする。
			"created only by a controller",
			slices.Concat(createdBy(apiserverUser, 40, ipAddress), createdBy(controllerUser, 42, "/registry/replicasets/default/web-7c9f")),
			"default/web-7c9f",
			[]string{ipAddress},
			false,
		},
		{
			// kube-apiserver が中で作ったものしかなければ、作られたものがないときと同じく、絞らない。
			"created only by kube-apiserver",
			slices.Concat(createdBy(apiserverUser, 40, ipAddress), []tracerfake.Call{endpointRules("default/web:http", 7)}),
			"", nil, true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			tracer, net := tracerfake.New(kcmProcess), netfake.New(kcm)
			rec := newRecorder(t, usecase.RecorderConfig{
				Tracer: tracer, Probes: probefake.New(kubectlProbes()...), Rules: builtinRules(t),
				Store: storefake.New(), Objects: identifierbuiltin.Identifier{}, Net: net,
			})
			header := deploymentHeader
			header.Object = domain.SubmittedObject{}
			recording, err := rec.Start(ctx, header, []usecase.Target{{Process: kcmProcess, Source: header.Source}})
			if err != nil {
				t.Fatal(err)
			}
			var steps int
			for _, c := range tc.calls {
				tracer.Run(kcmProcess, c)
				if c.Function != fnNewAttributes {
					steps++
				}
			}
			net.Connect(kcm, serviceFlow())
			tr, err := recording.Stop(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := tr.Validate(); err != nil {
				t.Fatal(err)
			}
			if len(tr.Steps) != steps || len(tr.Accesses) != 1 {
				t.Fatalf("%d steps and %d accesses, want %d and 1 (the requester is not a step)", len(tr.Steps), len(tr.Accesses), steps)
			}
			if got := originOf(t, tr); got != tc.wantOrigin {
				t.Errorf("origin = %q, want %q", got, tc.wantOrigin)
			}
			var unrelated []string
			for _, s := range tr.Steps {
				if slices.Contains(tr.Result.Unrelated, s.ID) {
					unrelated = append(unrelated, s.Extracted[extracted.Key]+s.Extracted[extracted.ServicePort])
				}
				if _, ok := s.Extracted[extracted.Requester]; ok != (s.Kind == "etcd-write") {
					t.Errorf("step %s (%s) extracted %v; only the writes have the requester", s.ID, s.Kind, s.Extracted)
				}
			}
			if !slices.Equal(unrelated, tc.wantUnrelated) {
				t.Errorf("unrelated = %v, want %v", unrelated, tc.wantUnrelated)
			}
			if got := !slices.Contains(tr.Result.Unrelated, tr.Accesses[0].ID); got != tc.wantAccess {
				t.Errorf("the access is related = %t, want %t", got, tc.wantAccess)
			}
		})
	}
}

// recordKubectl は、processes を追跡し、送信を待たずに probes で記録を始めrun で呼び出しを流し、完了したトレースを返す。run に渡す関数は、
// steps 個のステップが保存されるまで待つ。
func recordKubectl(t *testing.T, probes []domain.Probe, processes []domain.Process, run func(*tracerfake.Tracer, *usecase.Recording, func(steps int))) domain.Trace {
	t.Helper()
	ctx := context.Background()
	tracer, store := tracerfake.New(processes...), storefake.New()
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracer, Probes: probefake.New(probes...), Rules: builtinRules(t), Store: store, Objects: identifierbuiltin.Identifier{},
	})
	header := deploymentHeader
	header.Object = domain.SubmittedObject{}
	recording, err := rec.Start(ctx, header, []usecase.Target{{Process: processes[0], Source: header.Source}})
	mustDo(t, err)
	run(tracer, recording, func(steps int) { waitSteps(t, store, recording.ID(), steps) })
	tr, err := recording.Stop(ctx)
	mustDo(t, err)
	return tr
}

// 使う人が足した観測が、ユーザーを読む関数と書き込みの間にあっても、ユーザーは書き込みに付き、IPAddress は基準にならない。
func TestRequesterPassesOverAnAddedProbe(t *testing.T) {
	const fnStoreCreate = "k8s.io/apiserver/pkg/storage/etcd3.(*store).Create"
	added := domain.Probe{ID: "added", Component: kcm, Function: fnStoreCreate, Detail: domain.DetailStep, StepKind: "added"}
	calls := slices.Concat(
		createdBy(apiserverUser, 40, "/registry/ipaddresses/10.96.0.100"), createdBy(kubectlUser, 41, "/registry/services/specs/default/web"),
	)
	tr := recordKubectl(t, append(kubectlProbes(), added), []domain.Process{kcmProcess}, func(tracer *tracerfake.Tracer, _ *usecase.Recording, _ func(int)) {
		for _, c := range calls {
			tracer.Run(kcmProcess, c)
			if c.Function == fnNewAttributes {
				tracer.Run(kcmProcess, tracerfake.Call{Function: fnStoreCreate, Goroutine: c.Goroutine})
			}
		}
	})
	if got := originOf(t, tr); got != "default/web" {
		t.Errorf("origin = %q, want default/web", got)
	}
	var got []string
	for _, s := range tr.Steps {
		got = append(got, s.Kind+" "+s.Extracted[extracted.Requester])
	}
	if want := []string{"added ", "etcd-write " + apiserverUser, "added ", "etcd-write " + kubectlUser}; !slices.Equal(got, want) {
		t.Errorf("steps = %q, want %q", got, want)
	}
}

// 前のプロセスで読んで渡さなかったユーザーを、起動し直したプロセスの、同じ番号の goroutine の書き込みに付けない。
func TestRequesterStaysInItsProcess(t *testing.T) {
	restarted := kcmProcess
	restarted.PID++
	tr := recordKubectl(t, kubectlProbes(), []domain.Process{kcmProcess, restarted}, func(tracer *tracerfake.Tracer, recording *usecase.Recording, wait func(int)) {
		tracer.Run(kcmProcess, tracerfake.Call{Function: fnNewAttributes, Goroutine: 40, Extracted: map[string]string{extracted.Requester: kubectlUser}})
		tracer.Run(kcmProcess, endpointRules("default/web:http", 100))
		// 2つのプロセスのイベントは別の goroutine が読むので、前のプロセスのイベントが先に書き手に届くのを待つ。
		wait(1)
		mustDo(t, recording.Attach(context.Background(), usecase.Target{Process: restarted, Source: deploymentHeader.Source}))
		tracer.Run(restarted, tracerfake.Call{Function: fnEtcdPut, Goroutine: 40, Extracted: map[string]string{
			extracted.Key: "/registry/leases/kube-system/kcm", extracted.Succeeded: "true", extracted.ExpectedRevision: "77",
		}})
	})
	if len(tr.Steps) != 2 {
		t.Fatalf("%d steps, want 2", len(tr.Steps))
	}
	if got, ok := tr.Steps[1].Extracted[extracted.Requester]; ok {
		t.Errorf("the write in the new process has the requester %q of the old one", got)
	}
}
