package sse_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/sse"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// subscribe は、EventSource と同じ受け取り方（Last-Event-ID で続きから）で購読する。
func subscribe(url string) func(ctx context.Context, after domain.UIEventID) (<-chan domain.UIEvent, error) {
	return func(ctx context.Context, after domain.UIEventID) (<-chan domain.UIEvent, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		if after > 0 {
			req.Header.Set("Last-Event-ID", strconv.FormatUint(uint64(after), 10))
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		out := make(chan domain.UIEvent, 1024)
		go func() {
			defer close(out)
			defer resp.Body.Close()
			var cur domain.UIEvent
			sc := bufio.NewScanner(resp.Body)
			for sc.Scan() {
				line := sc.Text()
				switch {
				case line == "":
					if cur.Kind != "" {
						out <- cur
					}
					cur = domain.UIEvent{}
				case strings.HasPrefix(line, "id: "):
					n, _ := strconv.ParseUint(strings.TrimPrefix(line, "id: "), 10, 64)
					cur.ID = domain.UIEventID(n)
				case strings.HasPrefix(line, "event: "):
					cur.Kind = domain.UIEventKind(strings.TrimPrefix(line, "event: "))
				case strings.HasPrefix(line, "data: "):
					var env struct {
						Time time.Time       `json:"time"`
						Data json.RawMessage `json:"data"`
					}
					if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &env); err == nil {
						cur.Time, cur.Data = env.Time, env.Data
					}
				}
			}
		}()
		return out, nil
	}
}

func TestContract(t *testing.T) {
	contract.RunEventPublisher(t, func(t *testing.T) contract.EventPublisherFixture {
		p := sse.New()
		srv := httptest.NewServer(p.Handler())
		t.Cleanup(srv.Close)
		return contract.EventPublisherFixture{Publisher: p, Subscribe: subscribe(srv.URL)}
	})
}

func TestRejectsInvalidJSON(t *testing.T) {
	if _, err := sse.New().Publish(context.Background(), domain.UIEventLog, []byte("not json")); err == nil {
		t.Fatal("Publish accepted data that is not JSON")
	}
}

func TestRejectsBadLastEventID(t *testing.T) {
	srv := httptest.NewServer(sse.New().Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "?lastEventId=abc")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

func TestSlowSubscriberDoesNotBlockPublish(t *testing.T) {
	p := sse.New()
	srv := httptest.NewServer(p.Handler())
	defer srv.Close()
	// 読まない購読者がいても Publish は止まらない。
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 20000 {
			if _, err := p.Publish(context.Background(), domain.UIEventLog, []byte(`{"line":"x"}`)); err != nil {
				t.Errorf("Publish: %v", err)
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("Publish was blocked by a subscriber that does not read")
	}
}
