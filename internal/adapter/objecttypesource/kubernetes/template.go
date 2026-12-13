package kubernetes

import (
	"encoding/json"
	"fmt"

	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// templateName は、作ったテンプレートの metadata.name。
const templateName = "example"

// maxTemplateDepth は、テンプレートに入れる必須のフィールドの深さの上限。
const maxTemplateDepth = 8

// examples は、必須のフィールドだけでは送っても作成されない種類の、組み込みのテンプレート。
// Deployment は selector と template が必須だが、その中身（matchLabels、containers）は OpenAPI で必須でない。
// 要件の「replicas: 3 の Deployment を送信する」にそのまま使える形にする。
var examples = map[domain.GroupVersionKind]string{
	{Group: "apps", Version: "v1", Kind: "Deployment"}: `apiVersion: apps/v1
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
`,
}

// template は、フィールドの木からテンプレートを作る。apiVersion、kind、metadata（name と、namespace のある
// 種類では namespace）に、根の必須のフィールドと spec を足す。値は既定値、選択肢の最初、型の空の値の順に選び、
// object の中には必須のフィールドだけを入れる。status は入れない。
func template(gvk domain.GroupVersionKind, sch domain.FieldSchema, namespaced bool) ([]byte, error) {
	meta := map[string]any{"name": templateName}
	if namespaced {
		meta["namespace"] = kubeclient.DefaultNamespace
	}
	doc := map[string]any{"apiVersion": gvk.APIVersion(), "kind": gvk.Kind, "metadata": meta}
	for _, f := range sch.Fields {
		switch f.Name {
		case "apiVersion", "kind", "metadata", "status":
			continue
		}
		if f.Required || f.Name == "spec" {
			doc[f.Name] = placeholder(f, 1)
		}
	}
	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("kubernetes: template of %s %s: %w", gvk.APIVersion(), gvk.Kind, err)
	}
	return out, nil
}

func placeholder(f domain.FieldSchema, depth int) any {
	if f.Default != "" {
		return scalar(f.Type, f.Default)
	}
	if len(f.Enum) > 0 {
		return scalar(f.Type, f.Enum[0])
	}
	switch f.Type {
	case "object":
		m := map[string]any{}
		if depth < maxTemplateDepth {
			for _, c := range f.Fields {
				if c.Required {
					m[c.Name] = placeholder(c, depth+1)
				}
			}
		}
		return m
	case "array":
		return []any{}
	case "integer", "number":
		return 0
	case "boolean":
		return false
	default:
		return ""
	}
}

// scalar は、既定値や選択肢の文字列（jsonText の形）を、型に合う値に戻す。
func scalar(typ, text string) any {
	if typ == "string" || typ == "int-or-string" {
		return text
	}
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return text
	}
	return v
}
