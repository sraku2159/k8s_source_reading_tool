package kubernetes

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// TestOpenAPIDocumentsGet は、openAPIDocuments.get が目次と文書の応答のそれぞれの形をどう扱うかを、エラーの文言の
// 頭まで固定する。
func TestOpenAPIDocumentsGet(t *testing.T) {
	const root = `{"paths":{"api/v1":{"serverRelativeURL":"/openapi/v3/api/v1?hash=a&x=1"},"apis/apps/v1":{"serverRelativeURL":"/openapi/v3/apis/apps/v1"},"apis/empty/v1":{"serverRelativeURL":""},"apis/bad/v1":{"serverRelativeURL":"%zz"},"apis/broken/v1":{"serverRelativeURL":"/openapi/v3/apis/broken/v1"},"apis/gone/v1":{"serverRelativeURL":"/openapi/v3/apis/gone/v1"}}}`
	const doc = `{"openapi":"3.0.0","components":{"schemas":{}}}`
	for _, tc := range []struct {
		name, gv, rootBody string
		rootStatus         int
		wantErr            string // 空ならエラーなし。エラーの文の頭
		wantNotFound       bool
	}{
		{name: "core", gv: "v1", rootBody: root, rootStatus: 200},
		{name: "group", gv: "apps/v1", rootBody: root, rootStatus: 200},
		{name: "no document", gv: "v1", rootBody: `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`, rootStatus: 404, wantErr: "kubernetes: get /swagger.json (the cluster has no /openapi/v3 or /openapi/v2): "},
		{name: "v1.23 root goes on to v2 and swagger.json", gv: "v1", rootBody: `{"Paths":["api/v1"]}`, rootStatus: 200, wantErr: "kubernetes: get /swagger.json (the cluster has no /openapi/v3 or /openapi/v2): "},
		{name: "root fails", gv: "v1", rootBody: `{}`, rootStatus: 500, wantErr: "kubernetes: get /openapi/v3: "},
		{name: "root is not JSON", gv: "v1", rootBody: `<`, rootStatus: 200, wantErr: "kubernetes: parse /openapi/v3: "},
		{name: "not in root", gv: "batch/v1", rootBody: root, rootStatus: 200, wantErr: "kubernetes: OpenAPI v3 of batch/v1: " + domain.ErrNotFound.Error(), wantNotFound: true},
		{name: "empty URL", gv: "empty/v1", rootBody: root, rootStatus: 200, wantErr: "kubernetes: OpenAPI v3 of empty/v1: " + domain.ErrNotFound.Error(), wantNotFound: true},
		{name: "bad URL", gv: "bad/v1", rootBody: root, rootStatus: 200, wantErr: `kubernetes: OpenAPI v3 of bad/v1: bad URL "%zz": `},
		{name: "document is not JSON", gv: "broken/v1", rootBody: root, rootStatus: 200, wantErr: "kubernetes: parse OpenAPI v3 of broken/v1: "},
		{name: "document fails", gv: "gone/v1", rootBody: root, rootStatus: 200, wantErr: "kubernetes: get OpenAPI v3 of gone/v1: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var docGets atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/openapi/v3":
					w.WriteHeader(tc.rootStatus)
					_, _ = w.Write([]byte(tc.rootBody))
				case "/openapi/v3/api/v1":
					if r.URL.Query().Get("hash") != "a" || r.URL.Query().Get("x") != "1" {
						t.Errorf("query = %q", r.URL.RawQuery)
					}
					docGets.Add(1)
					_, _ = w.Write([]byte(doc))
				case "/openapi/v3/apis/apps/v1":
					docGets.Add(1)
					_, _ = w.Write([]byte(doc))
				case "/openapi/v3/apis/broken/v1":
					_, _ = w.Write([]byte(`<`))
				default:
					w.WriteHeader(404)
					_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`))
				}
			}))
			defer srv.Close()
			dc, err := discovery.NewDiscoveryClientForConfig(&rest.Config{Host: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			var o openAPIDocuments
			got, err := o.get(context.Background(), dc.RESTClient(), tc.gv)
			if tc.wantErr != "" {
				if err == nil || !strings.HasPrefix(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want prefix %q", err, tc.wantErr)
				}
				if errors.Is(err, domain.ErrNotFound) != tc.wantNotFound {
					t.Errorf("errors.Is(err, ErrNotFound) = %v", !tc.wantNotFound)
				}
				return
			}
			if err != nil || got == nil || got.Components.Schemas == nil {
				t.Fatalf("get = %+v, %v", got, err)
			}
			// 2回目は覚えた文書を返し、文書を読み直さない。
			again, err := o.get(context.Background(), dc.RESTClient(), tc.gv)
			if err != nil || again != got {
				t.Fatalf("second get = %p, %v; want the same document %p", again, err, got)
			}
			if n := docGets.Load(); n != 1 {
				t.Errorf("document was fetched %d times, want 1", n)
			}
		})
	}
}
