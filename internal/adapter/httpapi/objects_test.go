package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

var (
	configMap  = domain.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}
	deployment = domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}
	widget     = domain.GroupVersionKind{Group: "example.com", Version: "v1alpha1", Kind: "Widget"} // CRD
)

func (f *fixture) objectClient() uiv1connect.ObjectServiceClient {
	return uiv1connect.NewObjectServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

func (f *fixture) addKinds() {
	f.objects.Add(configMap, domain.FieldSchema{Type: "object", Fields: []domain.FieldSchema{
		{Name: "data", Type: "object", Description: "Data contains the configuration data."},
	}}, "apiVersion: v1\nkind: ConfigMap\n")
	f.objects.Add(deployment, domain.FieldSchema{Type: "object", Fields: []domain.FieldSchema{
		{Name: "spec", Type: "object", Required: true, Fields: []domain.FieldSchema{
			{Name: "replicas", Type: "integer", Default: "1"},
			{Name: "strategy", Type: "object", Fields: []domain.FieldSchema{
				{Name: "type", Type: "string", Enum: []string{"Recreate", "RollingUpdate"}},
			}},
			{Name: "template", Type: "object", Fields: []domain.FieldSchema{
				{Name: "spec", Type: "object", Fields: []domain.FieldSchema{
					{Name: "containers", Type: "array", Items: &domain.FieldSchema{Type: "object", Fields: []domain.FieldSchema{
						{Name: "image", Type: "string", Description: "Container image name."},
					}}},
				}},
			}},
		}},
	}}, "apiVersion: apps/v1\nkind: Deployment\n")
	f.objects.Add(widget, domain.FieldSchema{Type: "object"}, "apiVersion: example.com/v1alpha1\nkind: Widget\n")
}

func TestListKinds(t *testing.T) {
	f := newFixture(t)
	f.addKinds()
	resp, err := f.objectClient().ListKinds(t.Context(), connect.NewRequest(&uiv1.ListKindsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, k := range resp.Msg.GetKinds() {
		got = append(got, fmt.Sprintf("%s/%s/%s", k.GetGroup(), k.GetVersion(), k.GetKind()))
	}
	want := "/v1/ConfigMap,apps/v1/Deployment,example.com/v1alpha1/Widget"
	if strings.Join(got, ",") != want {
		t.Errorf("kinds = %v, want %s", got, want)
	}
}

// describer は、決めた説明とエラーを返す httpapi.KindDescriber。
type describer struct {
	descriptions map[domain.GroupVersionKind]string
	err          error
}

func (d describer) DescribeKinds(context.Context, []domain.GroupVersionKind) (map[domain.GroupVersionKind]string, error) {
	return d.descriptions, d.err
}

func TestDescribeKinds(t *testing.T) {
	unread := fmt.Errorf("OpenAPI v3 of example.com/v1alpha1: %w", domain.ErrNotFound)
	for name, tc := range map[string]struct {
		source     httpapi.KindDescriber
		want       string
		wantUnread string
		wantCode   connect.Code
	}{
		"all, in the order of the kinds": {
			source: describer{descriptions: map[domain.GroupVersionKind]string{widget: "", deployment: "Deployment enables updates.", configMap: "ConfigMap holds data."}},
			want:   "ConfigMap=ConfigMap holds data.;Deployment=Deployment enables updates.;Widget=",
		},
		"some could not be read": {
			source:     describer{descriptions: map[domain.GroupVersionKind]string{configMap: "ConfigMap holds data."}, err: unread},
			want:       "ConfigMap=ConfigMap holds data.",
			wantUnread: unread.Error(),
		},
		"none could be read":           {source: describer{err: unread}, wantCode: connect.CodeNotFound},
		"the source does not describe": {wantCode: connect.CodeUnimplemented},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Objects.Descriptions = tc.source })
			f.addKinds()
			resp, err := f.objectClient().DescribeKinds(t.Context(), connect.NewRequest(&uiv1.DescribeKindsRequest{}))
			if tc.wantCode != 0 {
				if connect.CodeOf(err) != tc.wantCode {
					t.Fatalf("err = %v, want %v", err, tc.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, d := range resp.Msg.GetDescriptions() {
				got = append(got, d.GetKind().GetKind()+"="+d.GetDescription())
			}
			if strings.Join(got, ";") != tc.want {
				t.Errorf("descriptions = %v, want %s", got, tc.want)
			}
			if resp.Msg.GetUnreadReason() != tc.wantUnread {
				t.Errorf("unread reason = %q, want %q", resp.Msg.GetUnreadReason(), tc.wantUnread)
			}
		})
	}
}

func TestGetKindReturnsTemplateAndSchema(t *testing.T) {
	f := newFixture(t)
	f.addKinds()
	resp, err := f.objectClient().GetKind(t.Context(), connect.NewRequest(&uiv1.GetKindRequest{Kind: &uiv1.ObjectKind{Group: "apps", Version: "v1", Kind: "Deployment"}}))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Msg.GetTemplate() != "apiVersion: apps/v1\nkind: Deployment\n" {
		t.Errorf("template = %q", resp.Msg.GetTemplate())
	}
	spec := resp.Msg.GetSchema().GetFields()[0]
	if spec.GetName() != "spec" || !spec.GetRequired() || spec.GetType() != "object" {
		t.Fatalf("spec = %v", spec)
	}
	if r := spec.GetFields()[0]; r.GetName() != "replicas" || r.GetDefault() != "1" {
		t.Errorf("replicas = %v", r)
	}
	if typ := spec.GetFields()[1].GetFields()[0]; strings.Join(typ.GetEnum(), ",") != "Recreate,RollingUpdate" {
		t.Errorf("strategy.type enum = %v", typ.GetEnum())
	}
	containers := spec.GetFields()[2].GetFields()[0].GetFields()[0]
	if containers.GetType() != "array" || containers.GetItems().GetFields()[0].GetDescription() != "Container image name." {
		t.Errorf("containers = %v", containers)
	}
	if spec.GetItems() != nil {
		t.Errorf("a non-array field has items: %v", spec.GetItems())
	}
}

func TestGetKindErrors(t *testing.T) {
	f := newFixture(t)
	f.addKinds()
	for _, tc := range []struct {
		kind *uiv1.ObjectKind
		want connect.Code
	}{
		{&uiv1.ObjectKind{Version: "v1", Kind: "Nothing"}, connect.CodeNotFound},
		{&uiv1.ObjectKind{Kind: "ConfigMap"}, connect.CodeInvalidArgument},
		{nil, connect.CodeInvalidArgument},
	} {
		_, err := f.objectClient().GetKind(t.Context(), connect.NewRequest(&uiv1.GetKindRequest{Kind: tc.kind}))
		if connect.CodeOf(err) != tc.want {
			t.Errorf("GetKind(%v): err = %v, want %v", tc.kind, err, tc.want)
		}
	}
}

// 作成、更新、patch、apply、削除を送り、結果と、送ったオブジェクトの種類、名前、namespace を返す。
func TestSubmitObjectOperations(t *testing.T) {
	f := newFixture(t)
	client := f.objectClient()
	manifest := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: web\n  namespace: default\nspec:\n  replicas: 2\n"
	submit := func(op string) *uiv1.SubmitObjectResponse {
		t.Helper()
		resp, err := client.SubmitObject(t.Context(), connect.NewRequest(&uiv1.SubmitObjectRequest{Operation: op, Manifest: manifest}))
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		return resp.Msg
	}
	created := submit("create")
	if k := created.GetKind(); k.GetGroup() != "apps" || k.GetVersion() != "v1" || k.GetKind() != "Deployment" ||
		created.GetName() != "web" || created.GetNamespace() != "default" || created.GetUid() == "" || created.GetResourceVersion() == "" {
		t.Errorf("create = %v", created)
	}
	updated := submit("update")
	if updated.GetUid() != created.GetUid() || updated.GetResourceVersion() == created.GetResourceVersion() {
		t.Errorf("update = %v, want the same uid and a new resourceVersion (create was %v)", updated, created)
	}
	patched := submit("patch")
	if patched.GetUid() != created.GetUid() || patched.GetResourceVersion() == updated.GetResourceVersion() {
		t.Errorf("patch = %v, want the same uid and a new resourceVersion (update was %v)", patched, updated)
	}
	applied := submit("apply")
	if applied.GetUid() != created.GetUid() || applied.GetResourceVersion() == patched.GetResourceVersion() {
		t.Errorf("apply = %v, want the same uid and a new resourceVersion (patch was %v)", applied, patched)
	}
	submit("delete")

	ops := []domain.Operation{domain.OperationCreate, domain.OperationUpdate, domain.OperationPatch, domain.OperationApply, domain.OperationDelete}
	subs := f.submitter.Submissions()
	if len(subs) != len(ops) {
		t.Fatalf("submissions = %+v", subs)
	}
	for i, op := range ops {
		s := subs[i]
		if s.Operation != op || s.Object.GVK != deployment || s.Object.Name != "web" || s.Object.Namespace != "default" || string(s.Object.Manifest) != manifest {
			t.Errorf("submission %d = %+v", i, s)
		}
	}
}

// core グループの種類（apiVersion に / がない）と JSON のマニフェストも送れる。
func TestSubmitObjectCoreGroupAndJSON(t *testing.T) {
	f := newFixture(t)
	resp, err := f.objectClient().SubmitObject(t.Context(), connect.NewRequest(&uiv1.SubmitObjectRequest{
		Operation: "create",
		Manifest:  `{"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "settings"}}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if k := resp.Msg.GetKind(); k.GetGroup() != "" || k.GetVersion() != "v1" || k.GetKind() != "ConfigMap" || resp.Msg.GetNamespace() != "" {
		t.Errorf("response = %v", resp.Msg)
	}
}

func TestSubmitObjectErrors(t *testing.T) {
	f := newFixture(t)
	client := f.objectClient()
	cm := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n"
	if _, err := client.SubmitObject(t.Context(), connect.NewRequest(&uiv1.SubmitObjectRequest{Operation: "create", Manifest: cm})); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, op, manifest string
		want               connect.Code
		message            string
	}{
		{"create twice", "create", cm, connect.CodeAlreadyExists, ""},
		{"update missing", "update", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: b\n", connect.CodeNotFound, ""},
		{"delete missing", "delete", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: b\n", connect.CodeNotFound, ""},
		{"unknown operation", "scale", cm, connect.CodeInvalidArgument, "operation"},
		{"broken yaml", "create", "apiVersion: [v1", connect.CodeInvalidArgument, "manifest"},
		{"no name", "create", "apiVersion: v1\nkind: ConfigMap\n", connect.CodeInvalidArgument, "metadata.name"},
		{"empty", "create", "", connect.CodeInvalidArgument, "apiVersion, kind, metadata.name"},
	} {
		_, err := client.SubmitObject(t.Context(), connect.NewRequest(&uiv1.SubmitObjectRequest{Operation: tc.op, Manifest: tc.manifest}))
		if connect.CodeOf(err) != tc.want || !strings.Contains(fmt.Sprint(err), tc.message) {
			t.Errorf("%s: err = %v, want %v containing %q", tc.name, err, tc.want, tc.message)
		}
	}
	if n := len(f.submitter.Submissions()); n != 1 {
		t.Errorf("%d submissions succeeded, want only the first create", n)
	}
}

// kube-apiserver が受け付けなかったなど、送信先のエラーの種類をそのまま返す。
func TestSubmitObjectMapsSubmitterErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want connect.Code
	}{
		{fmt.Errorf("%w: spec.replicas: Invalid value", domain.ErrInvalidArgument), connect.CodeInvalidArgument},
		{errors.New("connection refused"), connect.CodeInternal},
	} {
		srvClient := newFixtureWith(t, failingSubmitter{tc.err}).objectClient()
		_, err := srvClient.SubmitObject(t.Context(), connect.NewRequest(&uiv1.SubmitObjectRequest{Operation: "create", Manifest: "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n"}))
		if connect.CodeOf(err) != tc.want || !strings.Contains(fmt.Sprint(err), tc.err.Error()) {
			t.Errorf("submitter error %v: err = %v, want %v", tc.err, err, tc.want)
		}
	}
}

type failingSubmitter struct{ err error }

func (f failingSubmitter) Submit(context.Context, domain.Object, domain.Operation) (domain.SubmitResult, error) {
	return domain.SubmitResult{}, f.err
}
