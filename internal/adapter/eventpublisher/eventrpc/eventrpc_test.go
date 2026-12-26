package eventrpc_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/eventrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// serve は、p を EventService として待ち受け、生成したクライアントを返す。
func serve(t *testing.T, p *eventrpc.Publisher) uiv1connect.EventServiceClient {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(uiv1connect.NewEventServiceHandler(p))
	// ブラウザと同じく、TLS なしの HTTP/1.1 で話す。
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return uiv1connect.NewEventServiceClient(srv.Client(), srv.URL)
}

// watch は、after からストリームを読み、届いたメッセージを順にチャネルに流す。ストリームが終わるか ctx が終わると閉じる。
func watch(ctx context.Context, client uiv1connect.EventServiceClient, after string) (<-chan *uiv1.WatchEventsResponse, error) {
	stream, err := client.WatchEvents(ctx, connect.NewRequest(&uiv1.WatchEventsRequest{After: after}))
	if err != nil {
		return nil, err
	}
	// 最初のメッセージ（Heartbeat）かエラーが来るまで待ち、ストリームを始められたかを見分ける。
	if !stream.Receive() {
		_ = stream.Close()
		return nil, stream.Err()
	}
	out := make(chan *uiv1.WatchEventsResponse, 1024)
	go func() {
		defer close(out)
		defer stream.Close()
		for stream.Receive() {
			out <- stream.Msg()
		}
	}()
	return out, nil
}

// subscribe は、生成したクライアント（UI と同じ受け取り方）で購読し、UIEvent だけを domain の形にして流す。
func subscribe(p *eventrpc.Publisher, client uiv1connect.EventServiceClient) func(ctx context.Context, after domain.UIEventID) (<-chan domain.UIEvent, error) {
	return func(ctx context.Context, after domain.UIEventID) (<-chan domain.UIEvent, error) {
		cursor := ""
		if after > 0 {
			cursor = eventrpc.Cursor(p, after)
		}
		msgs, err := watch(ctx, client, cursor)
		if err != nil {
			return nil, err
		}
		out := make(chan domain.UIEvent, 1024)
		go func() {
			defer close(out)
			for m := range msgs {
				e := m.GetEvent()
				if e == nil {
					continue
				}
				_, num, _ := strings.Cut(e.GetId(), "-")
				n, _ := strconv.ParseUint(num, 10, 64)
				out <- domain.UIEvent{ID: domain.UIEventID(n), Kind: domain.UIEventKind(e.GetKind()), Time: e.GetTime().AsTime(), Data: []byte(e.GetData())}
			}
		}()
		return out, nil
	}
}

func TestContract(t *testing.T) {
	contract.RunEventPublisher(t, func(t *testing.T) contract.EventPublisherFixture {
		p := eventrpc.New(eventrpc.Config{})
		return contract.EventPublisherFixture{Publisher: p, Subscribe: subscribe(p, serve(t, p))}
	})
}

func TestRejectsInvalidData(t *testing.T) {
	p := eventrpc.New(eventrpc.Config{})
	for name, data := range map[string][]byte{"not json": []byte("not json"), "not utf-8": []byte("\"\xff\"")} {
		if _, err := p.Publish(context.Background(), domain.UIEventLog, data); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: err = %v, want ErrInvalidArgument", name, err)
		}
	}
	if _, err := p.Publish(context.Background(), "", []byte(`{}`)); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("empty kind: err = %v, want ErrInvalidArgument", err)
	}
}

func TestRejectsBadAfter(t *testing.T) {
	p := eventrpc.New(eventrpc.Config{})
	client := serve(t, p)
	for _, after := range []string{"abc", "-3", "gen-x"} {
		_, err := watch(t.Context(), client, after)
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("after %q: err = %v, want invalid_argument", after, err)
		}
	}
}

func TestHeartbeat(t *testing.T) {
	p := eventrpc.New(eventrpc.Config{Heartbeat: 20 * time.Millisecond})
	msgs, err := watch(t.Context(), serve(t, p), "")
	if err != nil {
		t.Fatal(err)
	}
	// 最初の Heartbeat は watch が読んだ。何も配信しなくても、続けて Heartbeat が届く。
	for range 2 {
		select {
		case m := <-msgs:
			if m.GetHeartbeat() == nil {
				t.Fatalf("got %v, want a heartbeat", m)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no heartbeat")
		}
	}
}

func TestSlowSubscriberDoesNotBlockPublish(t *testing.T) {
	p := eventrpc.New(eventrpc.Config{})
	client := serve(t, p)
	// 読まない購読者がいても Publish は止まらない。
	stream, err := client.WatchEvents(t.Context(), connect.NewRequest(&uiv1.WatchEventsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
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

// readKinds は、after からストリームを読み、Heartbeat を除いた want 個のメッセージの種類を返す。
func readKinds(t *testing.T, client uiv1connect.EventServiceClient, after string, want int) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	msgs, err := watch(ctx, client, after)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for m := range msgs {
		switch {
		case m.GetEvent() != nil:
			kinds = append(kinds, m.GetEvent().GetKind())
		case m.GetDropped() != nil:
			kinds = append(kinds, "dropped")
		}
		if len(kinds) == want {
			break
		}
	}
	return kinds
}

// 再起動（別の世代）したあとに、前の世代の id で求め直すと、欠けたことを知らせてから、新しい世代のイベントを最初から送る。
// まだイベントがなくても、すぐに知らせる（UI は、これを受けて状態を取り直す）。
func TestResumeWithIDFromAnotherGeneration(t *testing.T) {
	old := eventrpc.New(eventrpc.Config{})
	for range 3 {
		if _, err := old.Publish(context.Background(), domain.UIEventLog, []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
	}
	lastID := eventrpc.Cursor(old, 3)

	fresh := eventrpc.New(eventrpc.Config{})
	if eventrpc.Cursor(fresh, 3) == lastID {
		t.Fatal("two publishers share a generation")
	}
	client := serve(t, fresh)
	if got := readKinds(t, client, lastID, 1); len(got) != 1 || got[0] != "dropped" {
		t.Fatalf("got %v before any event, want dropped", got)
	}
	for range 5 {
		if _, err := fresh.Publish(context.Background(), domain.UIEventClusterProgress, []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
	}
	// 前の世代の 3 番は、新しい世代の番号としては途中だが、続きとして扱わない。
	got := readKinds(t, client, lastID, 6)
	if len(got) != 6 || got[0] != "dropped" {
		t.Fatalf("got %v (after %q), want dropped and then all 5 events of the new generation", got, lastID)
	}
	for _, k := range got[1:] {
		if k != string(domain.UIEventClusterProgress) {
			t.Errorf("got kind %q, want cluster-progress", k)
		}
	}
}

// 続きの番号が、覚えている範囲より古いときは、欠けたことを知らせてから続ける。
func TestEventsDroppedWhenCursorIsTooOld(t *testing.T) {
	p := eventrpc.New(eventrpc.Config{})
	for range 2*eventrpc.MaxEvents + 5 {
		if _, err := p.Publish(context.Background(), domain.UIEventLog, []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
	}
	client := serve(t, p)
	got := readKinds(t, client, eventrpc.Cursor(p, 1), 2)
	if len(got) != 2 || got[0] != "dropped" || got[1] != string(domain.UIEventLog) {
		t.Fatalf("got %v, want dropped and then log", got)
	}
	// 続きを指定しない新しいストリームには、欠けたことを知らせない。
	if got := readKinds(t, client, "", 1); len(got) != 1 || got[0] != string(domain.UIEventLog) {
		t.Errorf("fresh stream got %v first, want log", got)
	}
}
