package kubernetes_test

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient/kubeclienttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

var (
	configMap = kubeclienttest.ConfigMap
	widget    = kubeclienttest.Widget
)

func newSubmitter(t *testing.T, kubeconfig string) *kubernetes.Submitter {
	t.Helper()
	s, err := kubernetes.NewSubmitter(kubernetes.Config{Kubeconfig: kubeconfig})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContractObjectSubmitter(t *testing.T) {
	contract.RunObjectSubmitter(t, func(t *testing.T) contract.ObjectSubmitterFixture {
		return contract.ObjectSubmitterFixture{
			Submitter: newSubmitter(t, kubeclienttest.NewFakeAPIServer(t).Kubeconfig(t)),
			Object:    domain.Object{GVK: configMap, Namespace: "default", Name: "settings", Manifest: []byte("data:\n  mode: a\n")},
			Updated:   domain.Object{GVK: configMap, Namespace: "default", Name: "settings", Manifest: []byte("data:\n  mode: b\n")},
			Patch:     domain.Object{GVK: configMap, Namespace: "default", Name: "settings", Manifest: []byte("data:\n  mode: c\n")},
		}
	})
}

// 送信のたびに Audit-ID を作ってヘッダーに付け、kube-apiserver が返した値を結果にする。
func TestSubmitSendsAuditID(t *testing.T) {
	srv := kubeclienttest.NewFakeAPIServer(t)
	s := newSubmitter(t, srv.Kubeconfig(t))
	ctx := context.Background()
	obj := domain.Object{GVK: widget, Name: "w1", Manifest: []byte("spec:\n  size: small\n")}
	created, err := s.Submit(ctx, obj, domain.OperationCreate)
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := s.Submit(ctx, obj, domain.OperationDelete)
	if err != nil {
		t.Fatal(err)
	}
	got := srv.ReceivedAuditIDs()
	if !slices.Contains(got, created.AuditID) || !slices.Contains(got, deleted.AuditID) || created.AuditID == deleted.AuditID {
		t.Errorf("results' Audit-IDs %q, %q; the server received %v", created.AuditID, deleted.AuditID, got)
	}

	srv.SetAuditID("from-server")
	res, err := s.Submit(ctx, obj, domain.OperationCreate)
	if err != nil {
		t.Fatal(err)
	}
	if res.AuditID != "from-server" {
		t.Errorf("Audit-ID = %q, want the value the server returned", res.AuditID)
	}
}

// マニフェストにない apiVersion、kind、name、namespace は Object から埋め、食い違えば ErrInvalidArgument。
// namespace のない種類では namespace を外す。
func TestSubmitManifestFields(t *testing.T) {
	s := newSubmitter(t, kubeclienttest.NewFakeAPIServer(t).Kubeconfig(t))
	ctx := context.Background()
	for name, tc := range map[string]struct {
		obj  domain.Object
		want error
	}{
		"filled from the object": {domain.Object{GVK: configMap, Name: "a", Manifest: []byte("data: {}\n")}, nil},
		"json manifest":          {domain.Object{GVK: configMap, Namespace: "default", Manifest: []byte(`{"metadata":{"name":"b"}}`)}, nil},
		"namespace dropped":      {domain.Object{GVK: widget, Namespace: "default", Name: "c", Manifest: []byte("spec: {}\n")}, nil},
		"kind differs":           {domain.Object{GVK: configMap, Name: "d", Manifest: []byte("kind: Secret\n")}, domain.ErrInvalidArgument},
		"name differs":           {domain.Object{GVK: configMap, Name: "e", Manifest: []byte("metadata:\n  name: other\n")}, domain.ErrInvalidArgument},
		"no name":                {domain.Object{GVK: configMap}, domain.ErrInvalidArgument},
		"not an object":          {domain.Object{GVK: configMap, Name: "f", Manifest: []byte("- a\n")}, domain.ErrInvalidArgument},
		"unknown kind":           {domain.Object{GVK: domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Nope"}, Name: "g"}, domain.ErrNotFound},
		"unknown group":          {domain.Object{GVK: domain.GroupVersionKind{Group: "nope.invalid", Version: "v1", Kind: "Nope"}, Name: "h"}, domain.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.Submit(ctx, tc.obj, domain.OperationCreate)
			if tc.want == nil && err != nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("Submit = %v, want %v", err, tc.want)
			}
		})
	}
}

// ResolveNamespace は、Submit が送る先と同じ namespace を答える。
func TestResolveNamespaceMatchesSubmit(t *testing.T) {
	srv := kubeclienttest.NewFakeAPIServer(t)
	s := newSubmitter(t, srv.Kubeconfig(t))
	for _, tc := range []struct {
		name     string
		obj      domain.Object
		resource string
		want     string
	}{
		{"omitted", domain.Object{GVK: configMap, Name: "a"}, "configmaps", "default"},
		{"in the object", domain.Object{GVK: configMap, Namespace: "demo", Name: "b"}, "configmaps", "demo"},
		{"only in the manifest", domain.Object{GVK: configMap, Name: "c", Manifest: []byte("metadata:\n  namespace: demo\n")}, "configmaps", "demo"},
		{"cluster scoped", domain.Object{GVK: widget, Namespace: "demo", Name: "d", Manifest: []byte("metadata:\n  namespace: demo\n")}, "widgets", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.ResolveNamespace(t.Context(), tc.obj)
			if err != nil || got != tc.want {
				t.Errorf("ResolveNamespace = %q, %v, want %q", got, err, tc.want)
			}
			if _, err := s.Submit(t.Context(), tc.obj, domain.OperationCreate); err != nil {
				t.Fatal(err)
			}
			if srv.StoredObject(tc.resource, tc.want, tc.obj.Name) == nil {
				t.Errorf("Submit did not put %s in namespace %q", tc.obj.Name, tc.want)
			}
		})
	}
}

// クラスタが動いていなければ（kubeconfig がないか、つながらない）ErrNotReady、知らない種類なら ErrNotFound を返す。
func TestResolveNamespaceErrors(t *testing.T) {
	stopped := filepath.Join(t.TempDir(), "kubeconfig")
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	kubeclienttest.WriteKubeconfig(t, stopped, closed.URL)
	for _, tc := range []struct {
		name, kubeconfig string
		gvk              domain.GroupVersionKind
		want             error
	}{
		{"no kubeconfig", filepath.Join(t.TempDir(), "missing"), configMap, domain.ErrNotReady},
		{"kube-apiserver is stopped", stopped, configMap, domain.ErrNotReady},
		{"unknown kind", kubeclienttest.NewFakeAPIServer(t).Kubeconfig(t), domain.GroupVersionKind{Version: "v1", Kind: "Nope"}, domain.ErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newSubmitter(t, tc.kubeconfig).ResolveNamespace(t.Context(), domain.Object{GVK: tc.gvk, Name: "a"})
			if !errors.Is(err, tc.want) {
				t.Errorf("ResolveNamespace = %v, want %v", err, tc.want)
			}
		})
	}
}

// patch は差分だけを重ね、strategic merge patch を受け付けない種類（CRD の形の Widget）では merge patch で送り直す。
// apply は fieldManager を付けて送る（ないとフェイクのサーバーは 422 を返す）。
func TestSubmitPatchAndApply(t *testing.T) {
	srv := kubeclienttest.NewFakeAPIServer(t)
	s := newSubmitter(t, srv.Kubeconfig(t))
	ctx := context.Background()
	for name, tc := range map[string]struct {
		gvk      domain.GroupVersionKind
		resource string
		ns       string
		create   string
		patch    string
		field    string
		want     map[string]any
	}{
		"built-in kind uses strategic merge patch": {configMap, "configmaps", "default",
			"data:\n  mode: a\n  size: s\n", "data:\n  mode: b\n", "data", map[string]any{"mode": "b", "size": "s"}},
		"CRD falls back to merge patch": {widget, "widgets", "",
			"spec:\n  size: small\n  color: red\n", "spec:\n  size: large\n", "spec", map[string]any{"size": "large", "color": "red"}},
	} {
		t.Run(name, func(t *testing.T) {
			obj := domain.Object{GVK: tc.gvk, Namespace: tc.ns, Name: "p1", Manifest: []byte(tc.create)}
			if _, err := s.Submit(ctx, obj, domain.OperationApply); err != nil {
				t.Fatalf("apply: %v", err)
			}
			if _, err := s.Submit(ctx, domain.Object{GVK: tc.gvk, Namespace: tc.ns, Name: "p1", Manifest: []byte(tc.patch)}, domain.OperationPatch); err != nil {
				t.Fatalf("patch: %v", err)
			}
			got, _ := srv.StoredObject(tc.resource, tc.ns, "p1")[tc.field].(map[string]any)
			if !maps.Equal(got, tc.want) {
				t.Errorf("%s after patch = %v, want %v", tc.field, got, tc.want)
			}
		})
	}
}

// kube-apiserver が受け付けなかったことが確かなエラーだけ、Rejected で見分けられる。時間切れや 5xx では、作られたかどうかが
// 分からない。
func TestSubmitTellsWhetherItWasRejected(t *testing.T) {
	object := domain.Object{GVK: configMap, Name: "a"}
	// answering は、ConfigMap の作成にだけ handler で答え、discovery にはフェイクの kube-apiserver で答えるサーバーの kubeconfig を返す。
	answering := func(t *testing.T, handler http.HandlerFunc) string {
		t.Helper()
		fake := kubeclienttest.NewFakeAPIServer(t)
		upstream, err := url.Parse(fake.URL)
		if err != nil {
			t.Fatal(err)
		}
		proxy := httputil.NewSingleHostReverseProxy(upstream)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				handler(w, r)
				return
			}
			proxy.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		path := filepath.Join(t.TempDir(), "kubeconfig")
		kubeclienttest.WriteKubeconfig(t, path, srv.URL)
		return path
	}
	status := func(code int, reason string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { kubeclienttest.WriteStatus(w, code, reason, "no") }
	}
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		want    bool
	}{
		{"forbidden", status(http.StatusForbidden, "Forbidden"), true},
		{"conflict", status(http.StatusConflict, "Conflict"), true},
		{"invalid", status(http.StatusUnprocessableEntity, "Invalid"), true},
		{"internal error", status(http.StatusInternalServerError, "InternalError"), false},
		{"server timeout", status(http.StatusGatewayTimeout, "Timeout"), false},
		{"no answer in time", func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := kubernetes.NewSubmitter(kubernetes.Config{Kubeconfig: answering(t, tc.handler), Timeout: 300 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.Submit(t.Context(), object, domain.OperationCreate)
			if err == nil {
				t.Fatal("Submit succeeded")
			}
			var r interface{ Rejected() bool }
			if got := errors.As(err, &r) && r.Rejected(); got != tc.want {
				t.Errorf("%v: rejected = %v, want %v", err, got, tc.want)
			}
		})
	}
}
