package kubernetes_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeAPIServer は、テストのための小さな kube-apiserver。discovery（legacy の形）、OpenAPI v3、
// 3つのリソースの作成、置き換え、削除だけに答える。
//
//   - v1 ConfigMap（configmaps、namespace あり）
//   - apps/v1 Deployment（deployments、namespace あり。サブリソース deployments/status もある）
//   - example.com/v1alpha1 Widget（widgets、namespace なし。CRD の形の、自分を含むスキーマ）
//
// v1 には create できない componentstatuses も置く（ListKinds に並ばないことを確かめる）。
// Audit-ID は、リクエストのヘッダーにあればそれを、なければ作って、応答のヘッダーに返す。
type fakeAPIServer struct {
	*httptest.Server

	mu      sync.Mutex
	objects map[string]map[string]any
	rv      int
	audits  []string
	// overrideAuditID が空でなければ、応答の Audit-ID をこの値にする。
	overrideAuditID string
}

type fakeResource struct {
	groupVersion string // apps/v1、core は v1
	name         string
	kind         string
	namespaced   bool
	verbs        []string
}

var fakeResources = []fakeResource{
	{"v1", "configmaps", "ConfigMap", true, []string{"create", "delete", "get", "list", "update"}},
	{"v1", "componentstatuses", "ComponentStatus", false, []string{"get", "list"}},
	{"apps/v1", "deployments", "Deployment", true, []string{"create", "delete", "get", "list", "update"}},
	{"apps/v1", "deployments/status", "Deployment", true, []string{"get", "update"}},
	{"example.com/v1alpha1", "widgets", "Widget", false, []string{"create", "delete", "get", "list", "update"}},
}

func newFakeAPIServer(t *testing.T) *fakeAPIServer {
	t.Helper()
	s := &fakeAPIServer{objects: map[string]map[string]any{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// kubeconfig は、このサーバーを指す kubeconfig を書いてパスを返す。
func (s *fakeAPIServer) kubeconfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "admin.kubeconfig")
	writeKubeconfig(t, path, s.URL)
	return path
}

func writeKubeconfig(t *testing.T, path, server string) {
	t.Helper()
	content := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: fake
  cluster:
    server: %s
users:
- name: fake
  user: {}
contexts:
- name: fake
  context:
    cluster: fake
    user: fake
current-context: fake
`, server)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (s *fakeAPIServer) receivedAuditIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.audits...)
}

func (s *fakeAPIServer) serve(w http.ResponseWriter, r *http.Request) {
	audit := r.Header.Get("Audit-ID")
	s.mu.Lock()
	if audit != "" {
		s.audits = append(s.audits, audit)
	} else {
		audit = "server-generated-" + strconv.Itoa(len(s.audits))
	}
	if s.overrideAuditID != "" {
		audit = s.overrideAuditID
	}
	s.mu.Unlock()
	w.Header().Set("Audit-Id", audit)

	path := r.URL.Path
	switch {
	case path == "/api":
		writeJSON(w, http.StatusOK, map[string]any{"kind": "APIVersions", "versions": []string{"v1"},
			"serverAddressByClientCIDRs": []any{map[string]any{"clientCIDR": "0.0.0.0/0", "serverAddress": r.Host}}})
		return
	case path == "/apis":
		writeJSON(w, http.StatusOK, map[string]any{"kind": "APIGroupList", "apiVersion": "v1", "groups": []any{
			apiGroup("apps", "v1"), apiGroup("example.com", "v1alpha1"),
		}})
		return
	case path == "/openapi/v3":
		writeJSON(w, http.StatusOK, map[string]any{"paths": map[string]any{
			"api/v1":                    map[string]any{"serverRelativeURL": "/openapi/v3/api/v1?hash=core1"},
			"apis/apps/v1":              map[string]any{"serverRelativeURL": "/openapi/v3/apis/apps/v1?hash=apps1"},
			"apis/example.com/v1alpha1": map[string]any{"serverRelativeURL": "/openapi/v3/apis/example.com/v1alpha1?hash=widget1"},
		}})
		return
	case strings.HasPrefix(path, "/openapi/v3/"):
		doc, ok := openAPIDocs[strings.TrimPrefix(path, "/openapi/v3/")]
		if !ok || r.URL.Query().Get("hash") == "" {
			notFound(w, path)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, doc)
		return
	}
	for _, gv := range []string{"v1", "apps/v1", "example.com/v1alpha1"} {
		if path == gvPath(gv) {
			var resources []any
			for _, res := range fakeResources {
				if res.groupVersion == gv {
					resources = append(resources, map[string]any{"name": res.name, "kind": res.kind, "namespaced": res.namespaced,
						"verbs": res.verbs, "singularName": ""})
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"kind": "APIResourceList", "apiVersion": "v1", "groupVersion": gv, "resources": resources})
			return
		}
	}
	s.serveObject(w, r)
}

func apiGroup(group, version string) map[string]any {
	gv := map[string]any{"groupVersion": group + "/" + version, "version": version}
	return map[string]any{"name": group, "versions": []any{gv}, "preferredVersion": gv}
}

func gvPath(gv string) string {
	if strings.Contains(gv, "/") {
		return "/apis/" + gv
	}
	return "/api/" + gv
}

// serveObject は、<gvPath>[/namespaces/<ns>]/<resource>[/<name>] に答える。
func (s *fakeAPIServer) serveObject(w http.ResponseWriter, r *http.Request) {
	for _, res := range fakeResources {
		if strings.Contains(res.name, "/") || len(res.verbs) < 3 {
			continue
		}
		prefix := gvPath(res.groupVersion) + "/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			continue
		}
		rest := strings.Split(strings.TrimPrefix(r.URL.Path, prefix), "/")
		ns := ""
		if res.namespaced {
			if len(rest) < 3 || rest[0] != "namespaces" {
				continue
			}
			ns, rest = rest[1], rest[2:]
		}
		if rest[0] != res.name || len(rest) > 2 {
			continue
		}
		name := ""
		if len(rest) == 2 {
			name = rest[1]
		}
		s.handleObject(w, r, res, ns, name)
		return
	}
	notFound(w, r.URL.Path)
}

func (s *fakeAPIServer) handleObject(w http.ResponseWriter, r *http.Request, res fakeResource, ns, name string) {
	var body map[string]any
	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeStatus(w, http.StatusBadRequest, "BadRequest", err.Error())
			return
		}
		meta, _ := body["metadata"].(map[string]any)
		if meta == nil || meta["name"] == "" || body["apiVersion"] != res.groupVersion || body["kind"] != res.kind {
			writeStatus(w, http.StatusUnprocessableEntity, "Invalid", "apiVersion, kind, or metadata.name is wrong")
			return
		}
		if gotNS, _ := meta["namespace"].(string); gotNS != ns {
			writeStatus(w, http.StatusBadRequest, "BadRequest", fmt.Sprintf("namespace %q in body, %q in path", gotNS, ns))
			return
		}
		if r.Method == http.MethodPost {
			name, _ = meta["name"].(string)
		}
	}
	key := res.name + "/" + ns + "/" + name
	s.mu.Lock()
	defer s.mu.Unlock()
	current, exists := s.objects[key]
	switch {
	case r.Method == http.MethodPost && name != "":
		if exists {
			writeStatus(w, http.StatusConflict, "AlreadyExists", key+" already exists")
			return
		}
		s.rv++
		meta := body["metadata"].(map[string]any)
		meta["uid"] = "uid-" + strconv.Itoa(s.rv)
		meta["resourceVersion"] = strconv.Itoa(s.rv)
		s.objects[key] = body
		writeJSON(w, http.StatusCreated, body)
	case r.Method == http.MethodPut:
		if !exists {
			writeStatus(w, http.StatusNotFound, "NotFound", key+" not found")
			return
		}
		s.rv++
		meta := body["metadata"].(map[string]any)
		meta["uid"] = current["metadata"].(map[string]any)["uid"]
		meta["resourceVersion"] = strconv.Itoa(s.rv)
		s.objects[key] = body
		writeJSON(w, http.StatusOK, body)
	case r.Method == http.MethodDelete:
		if !exists {
			writeStatus(w, http.StatusNotFound, "NotFound", key+" not found")
			return
		}
		delete(s.objects, key)
		writeJSON(w, http.StatusOK, current)
	default:
		writeStatus(w, http.StatusMethodNotAllowed, "MethodNotAllowed", r.Method+" "+r.URL.Path)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeStatus(w http.ResponseWriter, code int, reason, message string) {
	writeJSON(w, code, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": reason, "message": message, "code": code})
}

func notFound(w http.ResponseWriter, path string) {
	writeStatus(w, http.StatusNotFound, "NotFound", path+" not found")
}

// openAPIDocs は、group と version ごとの OpenAPI v3 の文書。kube-apiserver が返す形（allOf で説明を付けた
// $ref、x-kubernetes-group-version-kind、x-kubernetes-int-or-string）を小さくまねる。
var openAPIDocs = map[string]string{
	"api/v1": `{"openapi":"3.0.0","components":{"schemas":{
  "io.k8s.api.core.v1.ConfigMap":{"type":"object","description":"ConfigMap holds configuration data for pods to consume.",
    "properties":{
      "apiVersion":{"type":"string","description":"APIVersion defines the versioned schema."},
      "kind":{"type":"string","description":"Kind is a string value representing the REST resource."},
      "metadata":{"allOf":[{"$ref":"#/components/schemas/io.k8s.apimachinery.pkg.apis.meta.v1.ObjectMeta"}],"default":{},"description":"Standard object's metadata."},
      "data":{"type":"object","additionalProperties":{"type":"string","default":""},"description":"Data contains the configuration data."},
      "immutable":{"type":"boolean","description":"Immutable, if set to true, ensures that data stored in the ConfigMap cannot be updated."}},
    "x-kubernetes-group-version-kind":[{"group":"","kind":"ConfigMap","version":"v1"}]},
  "io.k8s.api.core.v1.ComponentStatus":{"type":"object","properties":{},
    "x-kubernetes-group-version-kind":[{"group":"","kind":"ComponentStatus","version":"v1"}]},
  "io.k8s.apimachinery.pkg.apis.meta.v1.ObjectMeta":{"type":"object","description":"ObjectMeta is metadata that all persisted resources must have.",
    "properties":{"name":{"type":"string","description":"Name must be unique within a namespace."},
      "namespace":{"type":"string","description":"Namespace defines the space within which each name must be unique."}}}
}}}`,
	"apis/apps/v1": `{"openapi":"3.0.0","components":{"schemas":{
  "io.k8s.api.apps.v1.Deployment":{"type":"object","description":"Deployment enables declarative updates for Pods and ReplicaSets.",
    "properties":{
      "apiVersion":{"type":"string"},
      "kind":{"type":"string"},
      "metadata":{"allOf":[{"$ref":"#/components/schemas/io.k8s.apimachinery.pkg.apis.meta.v1.ObjectMeta"}],"default":{},"description":"Standard object's metadata."},
      "spec":{"allOf":[{"$ref":"#/components/schemas/io.k8s.api.apps.v1.DeploymentSpec"}],"default":{},"description":"Specification of the desired behavior of the Deployment."},
      "status":{"type":"object","description":"Most recently observed status of the Deployment."}},
    "x-kubernetes-group-version-kind":[{"group":"apps","kind":"Deployment","version":"v1"}]},
  "io.k8s.api.apps.v1.DeploymentSpec":{"type":"object","description":"DeploymentSpec is the specification of the desired behavior of the Deployment.",
    "required":["selector","template"],
    "properties":{
      "replicas":{"type":"integer","format":"int32","description":"Number of desired pods. Defaults to 1."},
      "selector":{"allOf":[{"$ref":"#/components/schemas/io.k8s.apimachinery.pkg.apis.meta.v1.LabelSelector"}],"description":"Label selector for pods."},
      "template":{"allOf":[{"$ref":"#/components/schemas/io.k8s.api.core.v1.PodTemplateSpec"}],"default":{},"description":"Template describes the pods that will be created."},
      "strategy":{"type":"object","properties":{"type":{"type":"string","enum":["Recreate","RollingUpdate"],"description":"Type of deployment."},
        "rollingUpdate":{"type":"object","properties":{"maxSurge":{"x-kubernetes-int-or-string":true,"description":"The maximum number of pods that can be scheduled above the desired number of pods."}}}}}}},
  "io.k8s.apimachinery.pkg.apis.meta.v1.LabelSelector":{"type":"object","description":"A label selector is a label query over a set of resources.",
    "properties":{"matchLabels":{"type":"object","additionalProperties":{"type":"string"},"description":"matchLabels is a map of {key,value} pairs."}}},
  "io.k8s.api.core.v1.PodTemplateSpec":{"type":"object","description":"PodTemplateSpec describes the data a pod should have when created from a template.",
    "properties":{"spec":{"type":"object","properties":{"containers":{"type":"array","description":"List of containers belonging to the pod.",
      "items":{"allOf":[{"$ref":"#/components/schemas/io.k8s.api.core.v1.Container"}],"default":{}}}}}}},
  "io.k8s.api.core.v1.Container":{"type":"object","description":"A single application container that you want to run within a pod.","required":["name"],
    "properties":{"name":{"type":"string","default":"","description":"Name of the container."},"image":{"type":"string","description":"Container image name."}}},
  "io.k8s.apimachinery.pkg.apis.meta.v1.ObjectMeta":{"type":"object","description":"ObjectMeta is metadata that all persisted resources must have.",
    "properties":{"name":{"type":"string"},"namespace":{"type":"string"}}}
}}}`,
	"apis/example.com/v1alpha1": `{"openapi":"3.0.0","components":{"schemas":{
  "com.example.v1alpha1.Widget":{"type":"object","description":"Widget is a custom resource for tests.","required":["spec"],
    "properties":{
      "apiVersion":{"type":"string"},
      "kind":{"type":"string"},
      "metadata":{"allOf":[{"$ref":"#/components/schemas/io.k8s.apimachinery.pkg.apis.meta.v1.ObjectMeta"}]},
      "spec":{"type":"object","required":["size","replicas"],"properties":{
        "size":{"type":"string","enum":["small","large"],"description":"Size of the widget."},
        "replicas":{"type":"integer","default":2,"description":"Number of widgets."},
        "child":{"$ref":"#/components/schemas/com.example.v1alpha1.Widget","description":"A nested widget."},
        "port":{"x-kubernetes-int-or-string":true,"anyOf":[{"type":"integer"},{"type":"string"}]}}}},
    "x-kubernetes-group-version-kind":[{"group":"example.com","kind":"Widget","version":"v1alpha1"}]},
  "io.k8s.apimachinery.pkg.apis.meta.v1.ObjectMeta":{"type":"object","properties":{"name":{"type":"string"}}}
}}}`,
}
