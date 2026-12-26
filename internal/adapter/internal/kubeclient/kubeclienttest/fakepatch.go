package kubeclienttest

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"

	"sigs.k8s.io/yaml"
)

// patchObject は PATCH に答える。kube-apiserver の振る舞いを小さくまねる。
//
//   - strategic merge patch と merge patch は、対象がなければ 404。差分は RFC 7386 の merge patch として重ねる
//     （このサーバーの種類では、strategic merge patch と結果が変わらない）。
//   - CRD の形の Widget は strategic merge patch を受け付けず 415 を返す（v1.36.0
//     staging/src/k8s.io/apiextensions-apiserver/pkg/apiserver/customresource_handler.go:327）。
//   - apply（application/apply-patch+yaml）は fieldManager がなければ 422、対象がなければ作成する。
//     フィールドの所有者は覚えず、衝突も起こさない。
func (s *FakeAPIServer) patchObject(w http.ResponseWriter, r *http.Request, res fakeResource, ns, name string) {
	contentType, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		WriteStatus(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	apply := false
	switch contentType {
	case "application/merge-patch+json":
	case "application/strategic-merge-patch+json":
		if res.groupVersion == "example.com/v1alpha1" {
			WriteStatus(w, http.StatusUnsupportedMediaType, "UnsupportedMediaType", "the body of the request was in an unknown format")
			return
		}
	case "application/apply-patch+yaml":
		if r.URL.Query().Get("fieldManager") == "" {
			WriteStatus(w, http.StatusUnprocessableEntity, "Invalid", "fieldManager: Required value: is required for apply patch")
			return
		}
		if raw, err = yaml.YAMLToJSON(raw); err != nil {
			WriteStatus(w, http.StatusBadRequest, "BadRequest", err.Error())
			return
		}
		apply = true
	default:
		WriteStatus(w, http.StatusUnsupportedMediaType, "UnsupportedMediaType", "unknown patch type "+contentType)
		return
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil || body == nil {
		WriteStatus(w, http.StatusBadRequest, "BadRequest", fmt.Sprintf("patch is not an object: %v", err))
		return
	}
	if msg := patchMismatch(body, res, ns, name); msg != "" {
		WriteStatus(w, http.StatusBadRequest, "BadRequest", msg)
		return
	}

	key := res.name + "/" + ns + "/" + name
	s.mu.Lock()
	defer s.mu.Unlock()
	current, exists := s.objects[key]
	code := http.StatusOK
	if !exists {
		if !apply {
			WriteStatus(w, http.StatusNotFound, "NotFound", key+" not found")
			return
		}
		s.rv++
		current = map[string]any{"apiVersion": res.groupVersion, "kind": res.kind,
			"metadata": map[string]any{"name": name, "namespace": ns, "uid": "uid-" + strconv.Itoa(s.rv)}}
		code = http.StatusCreated
	}
	merged := mergePatch(current, body)
	s.rv++
	merged["metadata"].(map[string]any)["uid"] = current["metadata"].(map[string]any)["uid"]
	merged["metadata"].(map[string]any)["resourceVersion"] = strconv.Itoa(s.rv)
	s.objects[key] = merged
	WriteJSON(w, code, merged)
}

// StoredObject は、置いてあるオブジェクトのコピーを返す（resource は configmaps のような名前、namespace のない種類では
// ns は空）。なければ nil。
func (s *FakeAPIServer) StoredObject(resource, ns, name string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, ok := s.objects[resource+"/"+ns+"/"+name]
	if !ok {
		return nil
	}
	raw, _ := json.Marshal(obj)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

// patchMismatch は、差分に書いた apiVersion、kind、metadata.name、metadata.namespace が宛先と食い違えば、その説明を返す。
func patchMismatch(body map[string]any, res fakeResource, ns, name string) string {
	meta, _ := body["metadata"].(map[string]any)
	for _, f := range []struct {
		field string
		got   any
		want  string
	}{
		{"apiVersion", body["apiVersion"], res.groupVersion},
		{"kind", body["kind"], res.kind},
		{"metadata.name", meta["name"], name},
		{"metadata.namespace", meta["namespace"], ns},
	} {
		if got, ok := f.got.(string); ok && got != "" && got != f.want {
			return fmt.Sprintf("%s %q in patch, %q in path", f.field, got, f.want)
		}
	}
	return ""
}

// mergePatch は、target に patch を RFC 7386 の merge patch として重ねた新しい値を返す。target は変えない。
// patch の null は消す。
func mergePatch(target, patch map[string]any) map[string]any {
	out := maps.Clone(target)
	if out == nil {
		out = map[string]any{}
	}
	for k, v := range patch {
		switch pv := v.(type) {
		case nil:
			delete(out, k)
		case map[string]any:
			tv, _ := out[k].(map[string]any)
			out[k] = mergePatch(tv, pv)
		default:
			out[k] = v
		}
	}
	return out
}
