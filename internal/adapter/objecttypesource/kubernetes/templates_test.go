package kubernetes_test

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient/kubeclienttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objecttypesource/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const deploymentTemplate = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: default
spec:
  replicas: 3
  selector:
    matchLabels:
      app: web
  template:
    metadata:
      labels:
        app: web
    spec:
      containers:
      - name: web
        image: nginx:1.27
`

// apps/v1 の Deployment のテンプレートは、定義のファイルに移す前と1文字も変わらない。
func TestDeploymentTemplateIsUnchanged(t *testing.T) {
	got, err := newTypeSource(t, kubeclienttest.NewFakeAPIServer(t).Kubeconfig(t)).Template(context.Background(), deployment)
	if err != nil || string(got) != deploymentTemplate {
		t.Errorf("Template = %q, %v, want\n%s", got, err, deploymentTemplate)
	}
}

// 組み込みのテンプレートは検証を通り、v1.8 以前の apiVersion も含む。
func TestBuiltinTemplates(t *testing.T) {
	ts := kubernetes.Templates()
	if err := kubernetes.TemplateKind().Validate(ts); err != nil {
		t.Fatal(err)
	}
	covered := map[string]bool{}
	for _, tmpl := range ts {
		for _, v := range tmpl.APIVersions {
			covered[v+" "+tmpl.Kind] = true
		}
	}
	for _, want := range []string{
		"apps/v1beta1 Deployment", "extensions/v1beta1 Deployment", "extensions/v1beta1 ReplicaSet", "extensions/v1beta1 DaemonSet",
		"apps/v1beta2 DaemonSet", "apps/v1 DaemonSet",
	} {
		if !covered[want] {
			t.Errorf("no built-in template of %s", want)
		}
	}
}

// Pod を作る組み込みのテンプレートどうしは、ラベルを分ける。同じだと、続けて送ったときに、あとの Deployment が前の ReplicaSet を引き取る。
func TestBuiltinTemplatesDoNotShareLabels(t *testing.T) {
	owner := map[string]string{}
	for _, tmpl := range kubernetes.Templates() {
		var m struct {
			Spec struct {
				Selector struct{ MatchLabels map[string]string }
				Template struct {
					Metadata struct{ Labels map[string]string }
				}
			}
		}
		if err := yaml.Unmarshal([]byte(tmpl.Manifest), &m); err != nil {
			t.Fatal(err)
		}
		labels := m.Spec.Selector.MatchLabels
		if len(labels) == 0 || !maps.Equal(labels, m.Spec.Template.Metadata.Labels) {
			t.Errorf("%s: selector %v, labels %v, want the same ones", tmpl.Name, labels, m.Spec.Template.Metadata.Labels)
		}
		if other, dup := owner[labels["app"]]; dup {
			t.Errorf("%s and %s share the label app=%s", tmpl.Name, other, labels["app"])
		}
		owner[labels["app"]] = tmpl.Name
	}
}

// テンプレートは、呼ばれるたびにいまの定義から作る。
func TestTemplateFollowsTheCurrentDefinitions(t *testing.T) {
	current := kubernetes.Templates()
	s, err := kubernetes.NewTypeSourceFrom(kubernetes.Config{Kubeconfig: kubeclienttest.NewFakeAPIServer(t).Kubeconfig(t)},
		func() []kubernetes.Template { return current })
	if err != nil {
		t.Fatal(err)
	}
	current = []kubernetes.Template{{Name: "deployment", Kind: "Deployment", APIVersions: []string{"apps/v1"}, Manifest: "metadata: {name: mine}\n"}}
	got, err := s.Template(context.Background(), deployment)
	if want := "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: mine}\n"; err != nil || string(got) != want {
		t.Errorf("Template = %q, %v, want %q", got, err, want)
	}
	if _, err := kubernetes.NewTypeSourceFrom(kubernetes.Config{Kubeconfig: "x"}, nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("NewTypeSourceFrom without templates: %v, want ErrInvalidArgument", err)
	}
}

func TestTemplateDefinitionErrors(t *testing.T) {
	const valid = "templates:\n  - {name: a, kind: Deployment, apiVersions: [apps/v1], manifest: \"metadata: {name: x}\"}\n"
	for name, c := range map[string]struct{ yaml, want string }{
		"no name":              {strings.Replace(valid, "name: a", `name: ""`, 1), "is empty or used twice"},
		"same name":            {valid + strings.TrimPrefix(strings.Replace(valid, "apps/v1", "apps/v2", 1), "templates:\n"), "is empty or used twice"},
		"no kind":              {strings.Replace(valid, "kind: Deployment", `kind: ""`, 1), "kind and apiVersions are required"},
		"no apiVersions":       {strings.Replace(valid, "[apps/v1]", "[]", 1), "kind and apiVersions are required"},
		"bad apiVersion":       {strings.Replace(valid, "apps/v1", "a/b/c", 1), "is not group/version"},
		"same kind twice":      {valid + strings.TrimPrefix(strings.Replace(valid, "name: a", "name: b", 1), "templates:\n"), `is already in "a"`},
		"empty manifest":       {strings.Replace(valid, "metadata: {name: x}", "", 1), "manifest is empty"},
		"manifest with a kind": {strings.Replace(valid, "metadata:", "kind: Pod, metadata:", 1), "manifest"},
		"JSON manifest":        {`{"templates": [{"name": "a", "kind": "Pod", "apiVersions": ["v1"], "manifest": "{\"metadata\": {\"name\": \"x\"}}"}]}`, "cannot follow the lines"},
		"indented manifest":    {strings.Replace(valid, `"metadata: {name: x}"`, `"  metadata: {name: x}\n  spec: {}"`, 1), "cannot follow the lines"},
		"document marker":      {strings.Replace(valid, `"metadata:`, `"---\nmetadata:`, 1), "cannot follow the lines"},
		"two documents":        {strings.Replace(valid, `{name: x}"`, `{name: x}\n---\nspec: {}"`, 1), "more than one document"},
		"broken manifest":      {strings.Replace(valid, "{name: x}", "{name", 1), "manifest"},
	} {
		t.Run(name, func(t *testing.T) {
			ts, err := kubernetes.LoadTemplates([]byte(c.yaml))
			if err != nil {
				t.Fatalf("LoadTemplates: %v\n%s", err, c.yaml)
			}
			if err := kubernetes.TemplateKind().Validate(ts); !errors.Is(err, domain.ErrInvalidArgument) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("Validate: %v, want ErrInvalidArgument with %q", err, c.want)
			}
		})
	}
	if _, err := kubernetes.LoadTemplates([]byte("templates:\n  - {name: a, script: x}\n")); err == nil {
		t.Error("LoadTemplates accepted an unknown field")
	}
}
