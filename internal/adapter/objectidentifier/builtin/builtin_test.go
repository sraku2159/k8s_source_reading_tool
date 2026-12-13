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

func TestObjectsContract(t *testing.T) {
	contract.RunObjectIdentifier(t, func(*testing.T) contract.ObjectIdentifierFixture {
		return contract.ObjectIdentifierFixture{
			Identifier: identifier.Identifier{},
			Event:      domain.Event{Probe: builtin.ProbeKCMDeploymentSync, Extracted: map[string]string{builtin.FieldKey: "default/web"}},
			Want:       domain.ObjectRef{Namespace: "default", Name: "web"},
			Unrelated:  domain.Event{Probe: "kcm-lease-renew"},
		}
	})
}
