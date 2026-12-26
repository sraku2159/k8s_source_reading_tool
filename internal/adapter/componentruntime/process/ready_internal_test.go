package process

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestAnswerOf(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   readyAnswer
	}{
		{http.StatusOK, readyYes},
		{http.StatusNoContent, readyYes},
		{http.StatusNotFound, readyMissing},
		{http.StatusServiceUnavailable, readyNo},
		{http.StatusForbidden, readyMissing},
		{http.StatusInternalServerError, readyNo},
	} {
		if got := answerOf(tc.status); got != tc.want {
			t.Errorf("answerOf(%d) = %v, want %v", tc.status, got, tc.want)
		}
	}
}

func TestFirstAnswering(t *testing.T) {
	// check は、ポート port の URL が a と答えること。
	type check struct {
		port string
		a    readyAnswer
	}
	const pid = 42
	for _, tc := range []struct {
		name   string
		checks []check
		// listens は、起動したプロセスが、答えたあとで待ち受けているポート。
		listens []string
		want    bool
	}{
		{name: "first ready", checks: []check{{"1", readyYes}, {"1", readyNo}}, want: true},
		{name: "first not ready does not fall back", checks: []check{{"1", readyNo}, {"1", readyYes}}},
		{name: "missing falls back to ready", checks: []check{{"1", readyMissing}, {"1", readyYes}}, want: true},
		{name: "missing falls back to not ready", checks: []check{{"1", readyMissing}, {"1", readyNo}}},
		{name: "all missing", checks: []check{{"1", readyMissing}, {"1", readyMissing}}},
		{name: "refused falls back to the port of the process", checks: []check{{"1", readyRefused}, {"2", readyYes}}, listens: []string{"2"}, want: true},
		{name: "refused falls back to the port of another process", checks: []check{{"1", readyRefused}, {"2", readyYes}}},
		{name: "refused falls back to not ready", checks: []check{{"1", readyRefused}, {"2", readyNo}}, listens: []string{"2"}},
		{name: "refused skips the same port", checks: []check{{"1", readyRefused}, {"1", readyYes}}, listens: []string{"1"}},
		{name: "refused, then missing, then ready", checks: []check{{"1", readyRefused}, {"2", readyMissing}, {"2", readyYes}}, listens: []string{"2"}, want: true},
		{name: "the refused port opened in the meantime", checks: []check{{"1", readyRefused}, {"2", readyYes}}, listens: []string{"1", "2"}},
		{name: "all refused", checks: []check{{"1", readyRefused}, {"2", readyRefused}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checks := make([]readyCheck, 0, len(tc.checks))
			for _, c := range tc.checks {
				checks = append(checks, readyCheck{port: c.port, ask: func(context.Context) readyAnswer { return c.a }})
			}
			listens := func(got int, port string) bool { return got == pid && slices.Contains(tc.listens, port) }
			if got := firstAnswering(checks, listens)(context.Background(), pid); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
	if firstAnswering(nil, nil) != nil {
		t.Error("got a check for no URLs, want nil")
	}
}

// 古い kube-proxy のように /livez に 404、/healthz に 200 を返すサーバで、予備の URL の応答で準備ができたとみなす。
func TestReadinessFallsBackOn404(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	r := &Runtime{}
	ready, err := r.newReadiness(definitionWithReady(srv.URL+"/livez", srv.URL+"/healthz"))
	if err != nil {
		t.Fatal(err)
	}
	if !ready(context.Background(), os.Getpid()) {
		t.Error("got not ready, want ready through the fallback URL")
	}
	only, err := r.newReadiness(definitionWithReady(srv.URL + "/livez"))
	if err != nil {
		t.Fatal(err)
	}
	if only(context.Background(), os.Getpid()) {
		t.Error("got ready without a fallback URL, want not ready")
	}
}

// 古い kube-apiserver のように、/readyz に匿名で問い合わせると 403、/healthz に 200 を返すサーバで、予備の URL の応答で
// 準備ができたとみなす。/healthz も 403 なら（新しい kube-apiserver の起動の途中）、準備はできていない。
func TestReadinessFallsBackOn403(t *testing.T) {
	healthz := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(healthz)
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	ready, err := (&Runtime{}).newReadiness(definitionWithReady(srv.URL+"/readyz", srv.URL+"/healthz"))
	if err != nil {
		t.Fatal(err)
	}
	if !ready(context.Background(), os.Getpid()) {
		t.Error("got not ready, want ready through the fallback URL")
	}
	healthz = http.StatusForbidden
	if ready(context.Background(), os.Getpid()) {
		t.Error("got ready while every URL answers 403, want not ready")
	}
}

// 古い kube-controller-manager のように、ReadyURL のポートで待ち受けていないときは、起動したプロセスが待ち受けている予備の URL の
// 答えで準備ができたとみなす。ほかのプロセスの答えは使わない。
func TestReadinessFallsBackOnRefusedConnection(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := "https://" + l.Addr().String() + "/healthz"
	l.Close()
	ready, err := (&Runtime{}).newReadiness(definitionWithReady(refused, srv.URL+"/healthz"))
	if err != nil {
		t.Fatal(err)
	}
	if !ready(context.Background(), os.Getpid()) {
		t.Error("got not ready, want ready through the fallback URL of the process")
	}
	if ready(context.Background(), os.Getppid()) {
		t.Error("got ready through the answer of another process, want not ready")
	}
}

func TestReadinessRejectsFallbackWithoutReadyURL(t *testing.T) {
	r := &Runtime{}
	d := definitionWithReady("")
	d.ReadyFallbackURLs = []string{"http://127.0.0.1:1/healthz"}
	if _, err := r.newReadiness(d); err == nil {
		t.Error("got no error, want an error for fallback URLs without a ready URL")
	}
	if _, err := r.newReadiness(definitionWithReady("http://127.0.0.1:1/livez", "http://192.0.2.1/healthz")); err == nil {
		t.Error("got no error, want an error for a fallback URL outside localhost")
	}
}

func definitionWithReady(ready string, fallbacks ...string) domain.ComponentDefinition {
	return domain.ComponentDefinition{Name: "c", ReadyURL: ready, ReadyFallbackURLs: fallbacks}
}
