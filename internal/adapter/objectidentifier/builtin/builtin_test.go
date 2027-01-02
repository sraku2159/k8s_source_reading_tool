package builtin_test

import (
	"reflect"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/extracted"
	identifier "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectidentifier/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestObjects(t *testing.T) {
	cases := []struct {
		name      string
		extracted map[string]string
		want      []domain.ObjectRef
	}{
		{"nothing extracted", nil, nil},
		{"workqueue key", map[string]string{extracted.Key: "default/web"}, []domain.ObjectRef{{Namespace: "default", Name: "web"}}},
		{"cluster-scoped workqueue key", map[string]string{extracted.Key: "node-1"}, []domain.ObjectRef{{Name: "node-1"}}},
		{"etcd key", map[string]string{extracted.Key: "/registry/deployments/default/web"}, []domain.ObjectRef{{Namespace: "default", Name: "web"}}},
		{"etcd key with group", map[string]string{extracted.Key: "/registry/example.com/widgets/default/w1"}, []domain.ObjectRef{{Namespace: "default", Name: "w1"}}},
		{"cluster-scoped etcd key", map[string]string{extracted.Key: "/registry/namespaces/default"}, []domain.ObjectRef{{Name: "default"}}},
		{"etcd prefix only", map[string]string{extracted.Key: "/registry/pods"}, nil},
		{"broken workqueue key", map[string]string{extracted.Key: "a/b/c"}, nil},
		{
			"own fields", map[string]string{extracted.Namespace: "default", extracted.Name: "web-7c9f-x2k4q", extracted.UID: "u-pod", extracted.OwnerUID: "u-rs"},
			[]domain.ObjectRef{{Namespace: "default", Name: "web-7c9f-x2k4q", UID: "u-pod", OwnerUID: "u-rs"}},
		},
		{
			"own fields and the same key", map[string]string{extracted.Namespace: "default", extracted.Name: "web", extracted.UID: "u1", extracted.Key: "default/web"},
			[]domain.ObjectRef{{Namespace: "default", Name: "web", UID: "u1"}},
		},
		{
			"uid and another key", map[string]string{extracted.UID: "u1", extracted.Key: "/registry/replicasets/default/web-7c9f"},
			[]domain.ObjectRef{{UID: "u1"}, {Namespace: "default", Name: "web-7c9f"}},
		},
		{
			"request for a deployment", map[string]string{extracted.Resource: "deployments", extracted.Namespace: "default", extracted.Name: "web"},
			[]domain.ObjectRef{{Namespace: "default", Name: "web"}},
		},
		{"request for an event", map[string]string{extracted.Resource: "events", extracted.Namespace: "default", extracted.Name: "web.17f3a"}, nil},
		{"service port", map[string]string{extracted.ServicePort: "default/web:http"}, []domain.ObjectRef{{Namespace: "default", Name: "web", Resource: "services/specs"}}},
		{"service port without a name", map[string]string{extracted.ServicePort: "default/web"}, []domain.ObjectRef{{Namespace: "default", Name: "web", Resource: "services/specs"}}},
		{"broken service port", map[string]string{extracted.ServicePort: "web:http"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := identifier.Identifier{}.Objects(domain.Event{Extracted: c.extracted})
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("Objects = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestCreated(t *testing.T) {
	create := func(key, expected, succeeded string) map[string]string {
		return map[string]string{extracted.Key: key, extracted.ExpectedRevision: expected, extracted.Succeeded: succeeded}
	}
	by := func(user string, x map[string]string) map[string]string {
		x[extracted.Requester] = user
		return x
	}
	service := domain.ObjectRef{Namespace: "default", Name: "web", Resource: "services/specs"}
	cases := []struct {
		name      string
		extracted map[string]string
		want      domain.ObjectRef
		wantOK    bool
	}{
		{"create", create("/registry/deployments/default/web", "0", "true"), domain.ObjectRef{Namespace: "default", Name: "web", Resource: "deployments"}, true},
		{"cluster-scoped create", create("/registry/namespaces/team-a", "0", "true"), domain.ObjectRef{Name: "team-a", Resource: "namespaces"}, true},
		{"custom resource", create("/registry/example.com/widgets/default/w1", "0", "true"), domain.ObjectRef{Namespace: "default", Name: "w1", Resource: "example.com/widgets"}, true},
		{"service by a user", by("system:admin", create("/registry/services/specs/default/web", "0", "true")), service, true},
		{"service by an unknown user", create("/registry/services/specs/default/web", "0", "true"), service, true},
		{"ip address by kube-apiserver itself", by("system:apiserver", create("/registry/ipaddresses/10.96.0.10", "0", "true")), domain.ObjectRef{}, false},
		{"endpoints by a controller", by("system:kube-controller-manager", create("/registry/services/endpoints/default/web", "0", "true")), domain.ObjectRef{Namespace: "default", Name: "web", Resource: "services/endpoints"}, true},
		{"update", create("/registry/deployments/default/web", "41", "true"), domain.ObjectRef{}, false},
		{"create that failed", create("/registry/deployments/default/web", "0", "false"), domain.ObjectRef{}, false},
		{"event object", create("/registry/events/default/web.17f3a", "0", "true"), domain.ObjectRef{}, false},
		{"workqueue key", create("default/web", "0", "true"), domain.ObjectRef{}, false},
		{"no expected revision", map[string]string{extracted.Key: "/registry/deployments/default/web", extracted.Succeeded: "true"}, domain.ObjectRef{}, false},
		{"etcd prefix only", create("/registry/pods", "0", "true"), domain.ObjectRef{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := identifier.Identifier{}.Created(domain.Event{Extracted: c.extracted})
			if got != c.want || ok != c.wantOK {
				t.Errorf("Created = %+v, %v; want %+v, %v", got, ok, c.want, c.wantOK)
			}
		})
	}
}

func TestObjectsContract(t *testing.T) {
	contract.RunObjectIdentifier(t, func(*testing.T) contract.ObjectIdentifierFixture {
		return contract.ObjectIdentifierFixture{
			Identifier: identifier.Identifier{},
			Event:      domain.Event{Probe: builtin.ProbeKCMDeploymentSync, Extracted: map[string]string{extracted.Key: "default/web"}},
			Want:       domain.ObjectRef{Namespace: "default", Name: "web"},
			Unrelated:  domain.Event{Probe: "kcm-lease-renew"},
			Creation: domain.Event{Probe: builtin.ProbeAPIServerEtcdWrite, Extracted: map[string]string{
				extracted.Key: "/registry/deployments/default/web", extracted.ExpectedRevision: "0", extracted.Succeeded: "true",
			}},
			Created: domain.ObjectRef{Namespace: "default", Name: "web", Resource: "deployments"},
		}
	})
}
