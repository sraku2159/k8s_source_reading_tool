// Package sse は port.EventPublisher の Server-Sent Events による実装。
//
// ブラウザのタブごとに1本の接続（Handler）を張り、イベントの種類は SSE の event の欄で分ける。
// 取りこぼしたイベントは、ブラウザの EventSource が再接続のときに送る Last-Event-ID から続けて送る。
// 配信したイベントは直近の MaxEvents 件以上を覚えておく（捨てるのは MaxEvents の2倍に達したときにまとめて行う）。
package sse

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

const (
	// MaxEvents は、再接続のために覚えておくイベントの数。
	MaxEvents = 10000
	// keepAlive は、何も流れないときにコメントを送る間隔。途中の経路に接続を切られないようにする。
	keepAlive = 15 * time.Second
)

// Publisher は port.EventPublisher の実装。Handler を HTTP のハンドラとして公開する。
// 遅い購読者が Publish を止めないよう、購読者ごとの待ち行列は持たず、覚えているイベントを番号で読ませる。
type Publisher struct {
	mu     sync.Mutex
	events []domain.UIEvent // 番号の順。
	last   domain.UIEventID
	// changed は、イベントが増えるたびに閉じて作り直す。購読者はこれを待つ。
	changed chan struct{}
}

var _ port.EventPublisher = (*Publisher)(nil)

// New は Publisher を返す。
func New() *Publisher { return &Publisher{changed: make(chan struct{})} }

// envelope は、SSE の data の欄に流す JSON。UIEvent の Time を運ぶために包む。
type envelope struct {
	Time time.Time       `json:"time"`
	Data json.RawMessage `json:"data"`
}

// Publish は port.EventPublisher を満たす。data は JSON でなければならない。
func (p *Publisher) Publish(ctx context.Context, kind domain.UIEventKind, data []byte) (domain.UIEventID, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if !json.Valid(data) {
		return 0, fmt.Errorf("sse publish %s: data is not valid JSON: %w", kind, domain.ErrInvalidArgument)
	}
	if kind == "" || strings.ContainsAny(string(kind), "\r\n") {
		return 0, fmt.Errorf("sse publish: invalid kind %q: %w", kind, domain.ErrInvalidArgument)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last++
	p.events = append(p.events, domain.UIEvent{ID: p.last, Kind: kind, Time: time.Now(), Data: slices.Clone(data)})
	if len(p.events) >= 2*MaxEvents { // 毎回ではなく、2倍になったときにまとめて捨てる
		p.events = slices.Clone(p.events[len(p.events)-MaxEvents:])
	}
	close(p.changed)
	p.changed = make(chan struct{})
	return p.last, nil
}

// after は、番号が after より大きいイベントと、次に待つ印を返す。
func (p *Publisher) after(after domain.UIEventID) ([]domain.UIEvent, <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i, _ := slices.BinarySearchFunc(p.events, after, func(e domain.UIEvent, id domain.UIEventID) int {
		if e.ID <= id {
			return -1
		}
		return 1
	})
	return slices.Clone(p.events[i:]), p.changed
}

// Handler は、イベントを text/event-stream で流す。続きは Last-Event-ID のヘッダー（なければ lastEventId の
// クエリ）で指定する。
func (p *Publisher) Handler() http.Handler {
	return http.HandlerFunc(p.serve)
}

func (p *Publisher) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming is not supported", http.StatusInternalServerError)
		return
	}
	cursor, err := lastEventID(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	// 再接続の間隔と、接続できたことをすぐに知らせる。
	_, _ = fmt.Fprint(w, "retry: 1000\n: connected\n\n")
	flusher.Flush()

	ticker := time.NewTicker(keepAlive)
	defer ticker.Stop()
	for {
		events, changed := p.after(cursor)
		for _, e := range events {
			if err := writeEvent(w, e); err != nil {
				return
			}
			cursor = e.ID
		}
		if len(events) > 0 {
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
			return
		case <-changed:
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func lastEventID(r *http.Request) (domain.UIEventID, error) {
	s := r.Header.Get("Last-Event-ID")
	if s == "" {
		s = r.URL.Query().Get("lastEventId")
	}
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid Last-Event-ID %q", s)
	}
	return domain.UIEventID(n), nil
}

func writeEvent(w http.ResponseWriter, e domain.UIEvent) error {
	body, err := json.Marshal(envelope{Time: e.Time, Data: e.Data})
	if err != nil {
		return err
	}
	// body は json.Marshal が作るので、改行を含まない。
	_, err = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.ID, e.Kind, body)
	return err
}
