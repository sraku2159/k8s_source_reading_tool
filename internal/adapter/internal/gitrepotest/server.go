package gitrepotest

import (
	"bytes"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Server は、Repo を http で配信する、本物の git のサーバー（git http-backend）。
type Server struct {
	// URL は、リポジトリの場所。
	URL string

	mu      sync.Mutex
	mode    Mode
	release chan struct{}
}

// Mode は、Server の応答のしかた。
type Mode int

const (
	// Serving は、ふつうに応答する。
	Serving Mode = iota
	// Holding は、次の pack を1つだけ、半分送ったところで送信をやめ、相手が切るまで待つ。ほかの要求には、ふつうに応答する。
	Holding
	// Refusing は、すべての要求に 503 を返す。
	Refusing
	// OldProtocol は、バージョン2のプロトコルを使えないサーバーとして応答する。ブランチやタグから直接指されていないコミットは送らない。
	OldProtocol
)

// Serve は、r を配信するサーバーを始める。テストが終わると止まる。
func Serve(t *testing.T, r *Repo) *Server {
	t.Helper()
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{
		Path: filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend"),
		Env:  []string{"GIT_PROJECT_ROOT=" + r.Dir, "GIT_HTTP_EXPORT_ALL=1"},
	}
	s := &Server{release: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mode, release := s.current()
		switch mode {
		case Refusing:
			http.Error(w, "refusing", http.StatusServiceUnavailable)
			return
		case OldProtocol:
			req.Header.Del("Git-Protocol")
		}
		rec := httptest.NewRecorder()
		backend.ServeHTTP(rec, req)
		body := rec.Body.Bytes()
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		if mode != Holding || !bytes.Contains(body, []byte("PACK")) || !s.hold() {
			_, _ = w.Write(body)
			return
		}
		_, _ = w.Write(body[:len(body)/2])
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-req.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { s.Set(Serving) })
	s.URL = srv.URL + "/.git"
	return s
}

// hold は、Holding なら Serving に戻して true を返す。
func (s *Server) hold() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.mode == Holding
	s.mode = Serving
	return held
}

// Set は、次の要求からの応答のしかたを変える。Holding で待っている応答は、途中で切る。
func (s *Server) Set(m Mode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.release)
	s.mode, s.release = m, make(chan struct{})
}

func (s *Server) current() (Mode, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mode, s.release
}
