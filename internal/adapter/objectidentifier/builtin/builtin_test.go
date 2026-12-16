package builtin_test

import (
	"reflect"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	identifier "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectidentifier/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestObjects(t *testing.T) {
	cases := []struct {
		name      string
		extracted map[string]string
		lost      int
		want      []domain.ObjectRef
	}{
		{"nothing extracted", nil, 0, nil},
		{"workqueue key", map[string]string{builtin.FieldKey: "default/web"}, 0, []domain.ObjectRef{{Namespace: "default", Name: "web"}}},
		{"cluster-scoped workqueue key", map[string]string{builtin.FieldKey: "node-1"}, 0, []domain.ObjectRef{{Name: "node-1"}}},
		{"etcd key", map[string]string{builtin.FieldKey: "/registry/deployments/default/web"}, 0, []domain.ObjectRef{{Namespace: "default", Name: "web"}}},
		{"etcd key with group", map[string]string{builtin.FieldKey: "/registry/example.com/widgets/default/w1"}, 0, []domain.ObjectRef{{Namespace: "default", Name: "w1"}}},
		{"cluster-scoped etcd key", map[string]string{builtin.FieldKey: "/registry/namespaces/default"}, 0, []domain.ObjectRef{{Name: "default"}}},
		{"etcd prefix only", map[string]string{builtin.FieldKey: "/registry/pods"}, 0, nil},
		{"broken workqueue key", map[string]string{builtin.FieldKey: "a/b/c"}, 0, nil},
		{
			"own fields", map[string]string{builtin.FieldNamespace: "default", builtin.FieldName: "web-7c9f-x2k4q", builtin.FieldUID: "u-pod", builtin.FieldOwnerUID: "u-rs"}, 0,
			[]domain.ObjectRef{{Namespace: "default", Name: "web-7c9f-x2k4q", UID: "u-pod", OwnerUID: "u-rs"}},
		},
		{
			"own fields and the same key", map[string]string{builtin.FieldNamespace: "default", builtin.FieldName: "web", builtin.FieldUID: "u1", builtin.FieldKey: "default/web"}, 0,
			[]domain.ObjectRef{{Namespace: "default", Name: "web", UID: "u1"}},
		},
		{
			"uid and another key", map[string]string{builtin.FieldUID: "u1", builtin.FieldKey: "/registry/replicasets/default/web-7c9f"}, 0,
			[]domain.ObjectRef{{UID: "u1"}, {Namespace: "default", Name: "web-7c9f"}},
		},
		{"lost", map[string]string{builtin.FieldKey: "default/web"}, 3, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := identifier.Identifier{}.Objects(domain.Event{Extracted: c.extracted, Lost: c.lost})
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("Objects = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestCreated(t *testing.T) {
	create := func(key, expected, succeeded string) map[string]string {
		return map[string]string{builtin.FieldKey: key, builtin.FieldExpectedRevision: expected, builtin.FieldSucceeded: succeeded}
	}
	cases := []struct {
		name      string
		extracted map[string]string
		lost      int
		want      domain.ObjectRef
		wantOK    bool
	}{
		{"create", create("/registry/deployments/default/web", "0", "true"), 0, domain.ObjectRef{Namespace: "default", Name: "web"}, true},
		{"cluster-scoped create", create("/registry/namespaces/team-a", "0", "true"), 0, domain.ObjectRef{Name: "team-a"}, true},
		{"update", create("/registry/deployments/default/web", "41", "true"), 0, domain.ObjectRef{}, false},
		{"create that failed", create("/registry/deployments/default/web", "0", "false"), 0, domain.ObjectRef{}, false},
		{"event object", create("/registry/events/default/web.17f3a", "0", "true"), 0, domain.ObjectRef{}, false},
		{"workqueue key", create("default/web", "0", "true"), 0, domain.ObjectRef{}, false},
		{"no expected revision", map[string]string{builtin.FieldKey: "/registry/deployments/default/web", builtin.FieldSucceeded: "true"}, 0, domain.ObjectRef{}, false},
		{"etcd prefix only", create("/registry/pods", "0", "true"), 0, domain.ObjectRef{}, false},
		{"lost", create("/registry/deployments/default/web", "0", "true"), 2, domain.ObjectRef{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := identifier.Identifier{}.Created(domain.Event{Extracted: c.extracted, Lost: c.lost})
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
			Event:      domain.Event{Probe: builtin.ProbeKCMDeploymentSync, Extracted: map[string]string{builtin.FieldKey: "default/web"}},
			Want:       domain.ObjectRef{Namespace: "default", Name: "web"},
			Unrelated:  domain.Event{Probe: "kcm-lease-renew"},
			Creation: domain.Event{Probe: builtin.ProbeAPIServerEtcdWrite, Extracted: map[string]string{
				builtin.FieldKey: "/registry/deployments/default/web", builtin.FieldExpectedRevision: "0", builtin.FieldSucceeded: "true",
			}},
			Created: domain.ObjectRef{Namespace: "default", Name: "web"},
		}
	})
}
