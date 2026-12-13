package github

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// TestQueryResponses は、query が GraphQL の応答のそれぞれの形をどう扱うかを、エラーの文言まで固定する。
func TestQueryResponses(t *testing.T) {
	type data struct{ A int }
	for _, tc := range []struct {
		name           string
		status         int
		body           string
		ignoreNotFound bool
		want           data
		wantErr        string
		wantNotFound   bool
	}{
		{name: "ok", status: 200, body: `{"data":{"a":1}}`, want: data{A: 1}},
		{name: "rejected token", status: 401, body: `{}`, wantErr: "github: the token was rejected (401)"},
		{name: "other status", status: 502, body: `{}`, wantErr: "github: unexpected status 502"},
		{name: "too large", status: 200, body: strings.Repeat(" ", maxResponseBytes+1), wantErr: "github: response is larger than 33554432 bytes"},
		{name: "not JSON", status: 200, body: `<html>`, wantErr: "github: decode response: invalid character '<' looking for beginning of value"},
		{name: "GraphQL errors before NOT_FOUND", status: 200, body: `{"data":{"a":1},"errors":[{"type":"NOT_FOUND","message":"n1"},{"type":"FORBIDDEN","message":"f1"},{"message":"x"}]}`, wantErr: "github: GraphQL errors: f1; x"},
		{name: "NOT_FOUND", status: 200, body: `{"data":{"a":1},"errors":[{"type":"NOT_FOUND","message":"n1"},{"type":"NOT_FOUND","message":"n2"}]}`, wantErr: domain.ErrNotFound.Error() + ": n1; n2", wantNotFound: true},
		{name: "NOT_FOUND ignored", status: 200, body: `{"data":{"a":2},"errors":[{"type":"NOT_FOUND","message":"n1"}]}`, ignoreNotFound: true, want: data{A: 2}},
		{name: "null data", status: 200, body: `{"data":null}`, wantErr: "github: response has no data"},
		{name: "no data", status: 200, body: `{}`, wantErr: "github: response has no data"},
		{name: "data of another shape", status: 200, body: `{"data":[1]}`, wantErr: "github: decode data: json: cannot unmarshal array into Go value of type github.data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Authorization"); got != "bearer tok" {
					t.Errorf("Authorization = %q", got)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			s, err := New(Config{Token: "tok", Endpoint: srv.URL, Client: srv.Client()})
			if err != nil {
				t.Fatal(err)
			}
			var got data
			err = s.query(context.Background(), "q", map[string]any{"v": 1}, &got, tc.ignoreNotFound)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("err = %v", err)
			case tc.wantErr != "" && (err == nil || err.Error() != tc.wantErr):
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
			if errors.Is(err, domain.ErrNotFound) != tc.wantNotFound {
				t.Errorf("errors.Is(err, ErrNotFound) = %v", !tc.wantNotFound)
			}
			if got != tc.want {
				t.Errorf("data = %+v, want %+v", got, tc.want)
			}
		})
	}
}
