// Package httpapi は、UI のための REST（JSON）の API と、ビルドした UI の配信を行う。
// イベントの配信（Server-Sent Events）は eventpublisher/sse の Handler を /api/events に置く。
//
// UI と API は localhost だけで待ち受け、Host と Origin のヘッダーを検査する（guard.go）。
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// Cluster は、API が使うクラスタの操作。usecase.Cluster が満たす。
type Cluster interface {
	Start(ctx context.Context, pins map[domain.SourceName]domain.SourceSpec) ([]domain.PreparedSource, error)
	Stop(ctx context.Context) error
	ResetData(ctx context.Context) error
	Status(ctx context.Context) ([]usecase.ComponentStateEvent, error)
	Sources() []usecase.ComponentSource
}

var _ Cluster = (*usecase.Cluster)(nil)

// Config は Server を組み立てる入力。
type Config struct {
	Cluster Cluster
	// Events は /api/events に置くハンドラ（eventpublisher/sse の Handler）。
	Events http.Handler
	// Publisher は、操作が失敗したときの結果を cluster-progress のイベントで UI に届ける先。
	// 手順に入る前の失敗（指定の誤りなど）は、手順の進み具合としては配信されないので、ここで補う。
	Publisher port.EventPublisher
	// UI はビルドした UI のファイル。index.html がなければ、UI を開いたときにビルドが要ることを知らせる。
	UI fs.FS
	// Port は待ち受けているポート。Host と Origin の検査に使う。
	Port string
	// Context は、起動、停止、データの初期化のように長くかかる操作の寿命。リクエストが終わっても続けるため、
	// リクエストの ctx は使わない。終わったら進行中の操作も止める。
	Context context.Context
	Logger  *slog.Logger
}

// Server は API と UI を配信する http.Handler。
type Server struct {
	cfg     Config
	log     *slog.Logger
	mux     *http.ServeMux
	busy    atomic.Bool
	pending sync.WaitGroup
}

// New は Server を返す。
func New(cfg Config) (*Server, error) {
	switch {
	case cfg.Cluster == nil:
		return nil, errors.New("httpapi: Cluster is required")
	case cfg.Events == nil:
		return nil, errors.New("httpapi: Events is required")
	case cfg.Publisher == nil:
		return nil, errors.New("httpapi: Publisher is required")
	case cfg.UI == nil:
		return nil, errors.New("httpapi: UI is required")
	case cfg.Port == "":
		return nil, errors.New("httpapi: Port is required")
	case cfg.Context == nil:
		return nil, errors.New("httpapi: Context is required")
	}
	s := &Server{cfg: cfg, log: cfg.Logger, mux: http.NewServeMux()}
	if s.log == nil {
		s.log = slog.Default()
	}
	s.mux.Handle("GET /api/events", cfg.Events)
	s.mux.HandleFunc("GET /api/cluster/status", s.status)
	s.mux.HandleFunc("GET /api/cluster/sources", s.sources)
	s.mux.HandleFunc("POST /api/cluster/start", s.start)
	s.mux.HandleFunc("POST /api/cluster/stop", s.stop)
	s.mux.HandleFunc("POST /api/cluster/reset-data", s.resetData)
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	s.mux.HandleFunc("/", s.ui)
	return s, nil
}

// Handler は Host と Origin を検査したうえでリクエストを処理する。
func (s *Server) Handler() http.Handler { return guard(s.cfg.Port, s.mux) }

// Wait は、進行中の操作が終わるのを待つ。cfg.Context を終わらせてから呼ぶ。
func (s *Server) Wait() { s.pending.Wait() }

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	states, err := s.cfg.Cluster.Status(r.Context())
	if err != nil {
		writeError(w, statusOf(err), err.Error())
		return
	}
	if states == nil {
		states = []usecase.ComponentStateEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"components": states})
}

func (s *Server) sources(w http.ResponseWriter, _ *http.Request) {
	sources := s.cfg.Cluster.Sources()
	writeJSON(w, http.StatusOK, map[string]any{"sources": sources})
}

type startRequest struct {
	// Pins は、ソースの名前ごとの参照先の指定。なければ定義の既定に従う。
	Pins map[string]struct {
		Location    string `json:"location"`
		Ref         string `json:"ref"`
		WorkingTree bool   `json:"workingTree"`
	} `json:"pins"`
}

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	var req startRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()                                         // 綴り間違いを黙って無視しない。
	if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) { // 本文なしは既定の指定
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	pins := make(map[domain.SourceName]domain.SourceSpec, len(req.Pins))
	for name, p := range req.Pins {
		pins[domain.SourceName(name)] = domain.SourceSpec{Location: p.Location, Ref: p.Ref, WorkingTree: p.WorkingTree}
	}
	s.accept(w, "start", func(ctx context.Context) error {
		_, err := s.cfg.Cluster.Start(ctx, pins)
		return err
	})
}

func (s *Server) stop(w http.ResponseWriter, _ *http.Request) {
	s.accept(w, "stop", s.cfg.Cluster.Stop)
}

func (s *Server) resetData(w http.ResponseWriter, _ *http.Request) {
	s.accept(w, "reset-data", s.cfg.Cluster.ResetData)
}

// accept は、長くかかる操作を裏で始めて 202 を返す。進み具合は cluster-progress と component-state の
// イベントで UI に届く。操作が進行中なら、重ねて始めずに 409 を返す（起動ボタンの二重押し）。
func (s *Server) accept(w http.ResponseWriter, op string, fn func(ctx context.Context) error) {
	if !s.busy.CompareAndSwap(false, true) {
		writeError(w, http.StatusConflict, "another cluster operation is in progress")
		return
	}
	s.pending.Add(1)
	go func() {
		defer s.pending.Done()
		defer s.busy.Store(false)
		if err := fn(s.cfg.Context); err != nil {
			s.log.Error("cluster operation failed", "op", op, "err", err)
			s.reportFailure(op, err)
		}
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{"operation": op, "status": "accepted"})
}

// reportFailure は、操作の失敗を、操作の名前の手順の失敗として UI に配信する。
func (s *Server) reportFailure(op string, cause error) {
	data, err := json.Marshal(usecase.ProgressEvent{Step: usecase.Step(op), Status: usecase.StatusFailed, Error: cause.Error()})
	if err != nil {
		return
	}
	// 終了のときに ctx が終わっていても、失敗は配信先に残す。
	if _, err := s.cfg.Publisher.Publish(context.WithoutCancel(s.cfg.Context), domain.UIEventClusterProgress, data); err != nil {
		s.log.Error("publish failure", "op", op, "err", err)
	}
}

// ui はビルドした UI のファイルを返す。ファイルがなければ index.html を返し、ルーティングは UI に任せる。
func (s *Server) ui(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	if info, err := fs.Stat(s.cfg.UI, name); err != nil || info.IsDir() {
		name = "index.html"
	}
	f, err := s.cfg.UI.Open(name)
	if err != nil {
		http.Error(w, "UI is not embedded in this binary: run `mise run build` (it builds the UI before Go), then start the rebuilt binary", http.StatusServiceUnavailable)
		return
	}
	defer f.Close()
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		http.Error(w, "UI file is not seekable", http.StatusInternalServerError)
		return
	}
	info, err := f.Stat()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, name, info.ModTime(), rs)
}

func statusOf(err error) int {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, domain.ErrInvalidArgument):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
