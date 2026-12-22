package process

import (
	"context"
	"net/http"
	"net/http/httptest"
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
	fixed := func(a readyAnswer) func(context.Context) readyAnswer {
		return func(context.Context) readyAnswer { return a }
	}
	for _, tc := range []struct {
		name   string
		probes []readyAnswer
		want   bool
	}{
		{name: "first ready", probes: []readyAnswer{readyYes, readyNo}, want: true},
		{name: "first not ready does not fall back", probes: []readyAnswer{readyNo, readyYes}, want: false},
		{name: "missing falls back to ready", probes: []readyAnswer{readyMissing, readyYes}, want: true},
		{name: "missing falls back to not ready", probes: []readyAnswer{readyMissing, readyNo}, want: false},
		{name: "all missing", probes: []readyAnswer{readyMissing, readyMissing}, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probes := make([]func(context.Context) readyAnswer, 0, len(tc.probes))
			for _, a := range tc.probes {
				probes = append(probes, fixed(a))
			}
			if got := firstAnswering(probes)(context.Background()); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
	if firstAnswering(nil) != nil {
		t.Error("got a check for no probes, want nil")
	}
}

// 古い kube-proxy のように /livez に 404、/healthz に 200 を返すサーバで、予備の URL の答えで準備ができたとみなす。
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
	ready, err := r.readiness(definitionWithReady(srv.URL+"/livez", srv.URL+"/healthz"))
	if err != nil {
		t.Fatal(err)
	}
	if !ready(context.Background()) {
		t.Error("got not ready, want ready through the fallback URL")
	}
	only, err := r.readiness(definitionWithReady(srv.URL + "/livez"))
	if err != nil {
		t.Fatal(err)
	}
	if only(context.Background()) {
		t.Error("got ready without a fallback URL, want not ready")
	}
}

// 古い kube-apiserver のように、/readyz に匿名で問い合わせると 403、/healthz に 200 を返すサーバで、予備の URL の答えで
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
	ready, err := (&Runtime{}).readiness(definitionWithReady(srv.URL+"/readyz", srv.URL+"/healthz"))
	if err != nil {
		t.Fatal(err)
	}
	if !ready(context.Background()) {
		t.Error("got not ready, want ready through the fallback URL")
	}
	healthz = http.StatusForbidden
	if ready(context.Background()) {
		t.Error("got ready while every URL answers 403, want not ready")
	}
}

func TestReadinessRejectsFallbackWithoutReadyURL(t *testing.T) {
	r := &Runtime{}
	d := definitionWithReady("")
	d.ReadyFallbackURLs = []string{"http://127.0.0.1:1/healthz"}
	if _, err := r.readiness(d); err == nil {
		t.Error("got no error, want an error for fallback URLs without a ready URL")
	}
	if _, err := r.readiness(definitionWithReady("http://127.0.0.1:1/livez", "http://192.0.2.1/healthz")); err == nil {
		t.Error("got no error, want an error for a fallback URL outside localhost")
	}
}

func definitionWithReady(ready string, fallbacks ...string) domain.ComponentDefinition {
	return domain.ComponentDefinition{Name: "c", ReadyURL: ready, ReadyFallbackURLs: fallbacks}
}
