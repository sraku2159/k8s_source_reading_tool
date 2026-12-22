package kubeclienttest

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
)

// openAPIV2Definitions は、openAPIDocs の型の定義を1つにまとめ、kube-apiserver が /openapi/v2 で返す形に直す。v3 との違いは、
// $ref の前置き、説明を付けた参照の書き方（allOf でなく $ref と並べる）、int-or-string の書き方（type と format）、デフォルトの値が
// ないこと。https://github.com/kubernetes/kubernetes/blob/v1.20.15/api/openapi-spec/swagger.json の形に合わせる。
func openAPIV2Definitions() map[string]any {
	out := map[string]any{}
	for gv, text := range openAPIDocs {
		var doc struct {
			Components struct {
				Schemas map[string]any `json:"schemas"`
			} `json:"components"`
		}
		if err := json.Unmarshal([]byte(text), &doc); err != nil {
			panic(fmt.Sprintf("openAPIDocs[%q]: %v", gv, err))
		}
		for name, schema := range doc.Components.Schemas {
			out[name] = toOpenAPIV2(schema)
		}
	}
	return out
}

func toOpenAPIV2(v any) any {
	switch v := v.(type) {
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			out[i] = toOpenAPIV2(e)
		}
		return out
	case map[string]any:
		return schemaToOpenAPIV2(v)
	default:
		return v
	}
}

func schemaToOpenAPIV2(s map[string]any) map[string]any {
	s = maps.Clone(s)
	if all, ok := s["allOf"].([]any); ok && len(all) == 1 {
		if ref, ok := all[0].(map[string]any); ok {
			delete(s, "allOf")
			maps.Copy(s, ref)
		}
	}
	delete(s, "default")
	if s["x-kubernetes-int-or-string"] == true {
		s["type"], s["format"] = "string", "int-or-string"
	}
	for k, v := range s {
		if ref, ok := v.(string); ok && k == "$ref" {
			s[k] = "#/definitions/" + strings.TrimPrefix(ref, "#/components/schemas/")
			continue
		}
		s[k] = toOpenAPIV2(v)
	}
	return s
}
