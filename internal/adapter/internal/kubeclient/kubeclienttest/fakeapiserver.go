// Package kubeclienttest は、kube-apiserver と話す実装のテストで共有する道具を置く。フェイクの kube-apiserver
// （FakeAPIServer）、kubeconfig を書く関数、本物の kube-apiserver で動かす契約テストのための関数がある。
package kubeclienttest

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
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// FakeAPIServer が答える種類。
var (
	ConfigMap  = domain.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}
	Deployment = domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}
	Widget     = domain.GroupVersionKind{Group: "example.com", Version: "v1alpha1", Kind: "Widget"}
)

// FakeAPIServer は、テストのための小さな kube-apiserver。discovery（グループとバージョンごとの形）、OpenAPI v3 と v2、
// 3つのリソースの作成、置き換え、削除、patch、apply だけに答える（patch と apply は fakepatch.go）。
//
//   - v1 ConfigMap（configmaps、namespace あり）
//   - apps/v1 Deployment（deployments、namespace あり。サブリソース deployments/status もある）
//   - example.com/v1alpha1 Widget（widgets、namespace なし。CRD の形の、自分を含むスキーマ）
//
// v1 には create できない componentstatuses も置く（ListKinds に並ばないことを確かめる）。
// Audit-ID は、リクエストのヘッダーにあればそれを、なければ作って、応答のヘッダーに返す。
type FakeAPIServer struct {
	*httptest.Server

	mu      sync.Mutex
	objects map[string]map[string]any
	rv      int
	audits  []string
	// withoutOpenAPIV3 なら、/openapi/v3 に 404 を返す。
	withoutOpenAPIV3 bool
	// old なら、v1.9 以前の kube-apiserver のように答える（BehaveLikeV1Dot6）。
	old bool
	// paths は、受け取ったリクエストのパスを受け取った順に並べたもの。
	paths []string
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
	{"v1", "configmaps", "ConfigMap", true, []string{"create", "delete", "get", "list", "patch", "update"}},
	{"v1", "componentstatuses", "ComponentStatus", false, []string{"get", "list"}},
	{"apps/v1", "deployments", "Deployment", true, []string{"create", "delete", "get", "list", "patch", "update"}},
	{"apps/v1", "deployments/status", "Deployment", true, []string{"get", "update"}},
	{"example.com/v1alpha1", "widgets", "Widget", false, []string{"create", "delete", "get", "list", "patch", "update"}},
}

// NewFakeAPIServer は FakeAPIServer を起動する。テストが終わると止める。
func NewFakeAPIServer(t *testing.T) *FakeAPIServer {
	t.Helper()
	s := &FakeAPIServer{objects: map[string]map[string]any{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// DisableOpenAPIV3 は、/openapi/v3 のない古い kube-apiserver（Kubernetes v1.22 以前）のように答えるようにする。
func (s *FakeAPIServer) DisableOpenAPIV3() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.withoutOpenAPIV3 = true
}

// BehaveLikeV1Dot6 は、v1.6 の kube-apiserver のように答えるようにする。aggregated discovery を求められると 406 を返し、OpenAPI の
// 文書は /swagger.json だけで返す。
func (s *FakeAPIServer) BehaveLikeV1Dot6() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.withoutOpenAPIV3, s.old = true, true
}

// ReceivedPaths は、リクエストのパスを受け取った順に返す。
func (s *FakeAPIServer) ReceivedPaths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...)
}

// Kubeconfig は、このサーバーを指す kubeconfig を書いてパスを返す。
func (s *FakeAPIServer) Kubeconfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "admin.kubeconfig")
	WriteKubeconfig(t, path, s.URL)
	return path
}

// WriteKubeconfig は、server を指す kubeconfig を path に書く。
func WriteKubeconfig(t *testing.T, path, server string) {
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

// ReceivedAuditIDs は、リクエストのヘッダーで受け取った Audit-ID を受け取った順に返す。
func (s *FakeAPIServer) ReceivedAuditIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.audits...)
}

// SetAuditID は、応答の Audit-ID を id にする。空なら、リクエストのヘッダーの値か作った値に戻す。
func (s *FakeAPIServer) SetAuditID(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.overrideAuditID = id
}

func (s *FakeAPIServer) serve(w http.ResponseWriter, r *http.Request) {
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
	withoutV3, old := s.withoutOpenAPIV3, s.old
	s.paths = append(s.paths, r.URL.Path)
	s.mu.Unlock()
	w.Header().Set("Audit-Id", audit)

	path := r.URL.Path
	switch {
	case old && (path == "/api" || path == "/apis") && strings.Contains(r.Header.Get("Accept"), "apidiscovery.k8s.io"):
		WriteStatus(w, http.StatusNotAcceptable, "NotAcceptable", "only the following media types are accepted: application/json")
		return
	case old && path == "/openapi/v2", !old && path == "/swagger.json":
		notFound(w, path)
		return
	case path == "/api":
		WriteJSON(w, http.StatusOK, map[string]any{"kind": "APIVersions", "versions": []string{"v1"},
			"serverAddressByClientCIDRs": []any{map[string]any{"clientCIDR": "0.0.0.0/0", "serverAddress": r.Host}}})
		return
	case path == "/apis":
		WriteJSON(w, http.StatusOK, map[string]any{"kind": "APIGroupList", "apiVersion": "v1", "groups": []any{
			apiGroup("apps", "v1"), apiGroup("example.com", "v1alpha1"),
		}})
		return
	case path == "/openapi/v2", path == "/swagger.json":
		WriteJSON(w, http.StatusOK, map[string]any{"swagger": "2.0", "definitions": openAPIV2Definitions()})
		return
	case withoutV3 && strings.HasPrefix(path, "/openapi/v3"):
		notFound(w, path)
		return
	case path == "/openapi/v3":
		WriteJSON(w, http.StatusOK, map[string]any{"paths": map[string]any{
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
			WriteJSON(w, http.StatusOK, map[string]any{"kind": "APIResourceList", "apiVersion": "v1", "groupVersion": gv, "resources": resources})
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
func (s *FakeAPIServer) serveObject(w http.ResponseWriter, r *http.Request) {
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

func (s *FakeAPIServer) handleObject(w http.ResponseWriter, r *http.Request, res fakeResource, ns, name string) {
	if r.Method == http.MethodPatch && name != "" {
		s.patchObject(w, r, res, ns, name)
		return
	}
	var body map[string]any
	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			WriteStatus(w, http.StatusBadRequest, "BadRequest", err.Error())
			return
		}
		meta, _ := body["metadata"].(map[string]any)
		if meta == nil || meta["name"] == "" || body["apiVersion"] != res.groupVersion || body["kind"] != res.kind {
			WriteStatus(w, http.StatusUnprocessableEntity, "Invalid", "apiVersion, kind, or metadata.name is wrong")
			return
		}
		if gotNS, _ := meta["namespace"].(string); gotNS != ns {
			WriteStatus(w, http.StatusBadRequest, "BadRequest", fmt.Sprintf("namespace %q in body, %q in path", gotNS, ns))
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
			WriteStatus(w, http.StatusConflict, "AlreadyExists", key+" already exists")
			return
		}
		s.rv++
		meta := body["metadata"].(map[string]any)
		meta["uid"] = "uid-" + strconv.Itoa(s.rv)
		meta["resourceVersion"] = strconv.Itoa(s.rv)
		s.objects[key] = body
		WriteJSON(w, http.StatusCreated, body)
	case r.Method == http.MethodPut:
		if !exists {
			WriteStatus(w, http.StatusNotFound, "NotFound", key+" not found")
			return
		}
		s.rv++
		meta := body["metadata"].(map[string]any)
		meta["uid"] = current["metadata"].(map[string]any)["uid"]
		meta["resourceVersion"] = strconv.Itoa(s.rv)
		s.objects[key] = body
		WriteJSON(w, http.StatusOK, body)
	case r.Method == http.MethodDelete:
		if !exists {
			WriteStatus(w, http.StatusNotFound, "NotFound", key+" not found")
			return
		}
		delete(s.objects, key)
		WriteJSON(w, http.StatusOK, current)
	default:
		WriteStatus(w, http.StatusMethodNotAllowed, "MethodNotAllowed", r.Method+" "+r.URL.Path)
	}
}

// WriteJSON は、v を JSON にして code の応答で返す。
func WriteJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// WriteStatus は、kube-apiserver の失敗の応答（Status）を返す。
func WriteStatus(w http.ResponseWriter, code int, reason, message string) {
	WriteJSON(w, code, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": reason, "message": message, "code": code})
}

func notFound(w http.ResponseWriter, path string) {
	WriteStatus(w, http.StatusNotFound, "NotFound", path+" not found")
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

// APIServerKubeconfig は、本物の kube-apiserver で動かすテストの kubeconfig のパス（KAIDOKU_KUBECONFIG）を返す。
// なければテストを失敗にする。
func APIServerKubeconfig(t *testing.T) string {
	t.Helper()
	path := os.Getenv("KAIDOKU_KUBECONFIG")
	if path == "" {
		t.Fatal("set KAIDOKU_KUBECONFIG to the kubeconfig of a running cluster")
	}
	return path
}

// UniqueSuffix は、テストで作るオブジェクトの名前に付ける、実行ごとに違う文字列を返す。
func UniqueSuffix() string { return fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000) }

// WaitFor は、cond が真を返すまで1秒ごとに呼ぶ。1分で真にならなければテストを失敗にする。
func WaitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(time.Second)
	}
}
