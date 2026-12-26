// Package eventrpc は port.EventPublisher の、Connect のサーバーからのストリーム（api/ui/v1 の EventService）による実装。
//
// ブラウザのタブごとに1本のストリーム（WatchEvents）を張り、イベントの種類は UIEvent の kind で分ける。
// 取りこぼしたイベントは、UI が受け取った最後の id を WatchEventsRequest.after に渡して求め直すと、続きから送る。
// 配信したイベントは直近の MaxEvents 件以上を覚えておく（捨てるのは MaxEvents の2倍に達したときにまとめて行う）。
package eventrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

const (
	// MaxEvents は、続きから送るために覚えておくイベントの数。
	MaxEvents = 10000
	// DefaultHeartbeat は、ストリームの中で Heartbeat を送る間隔のデフォルト（api/ui/v1 の WatchEvents の決まり）。
	DefaultHeartbeat = 15 * time.Second
)

// Publisher は port.EventPublisher と、api/ui/v1 の EventService の実装。
// 遅い購読者が Publish を止めないよう、購読者ごとの待ち行列は持たず、覚えているイベントを番号で読ませる。
type Publisher struct {
	heartbeat time.Duration
	// generation は、この Publisher（プロセス）の世代。番号は世代ごとに1から数え直すので、
	// 再起動したあとの番号と取り違えないよう、イベントの id に世代を含める（<世代>-<番号>）。
	generation string

	mu     sync.Mutex
	events []domain.UIEvent // 番号の順。
	last   domain.UIEventID
	// changed は、イベントが増えるたびに閉じて作り直す。購読者はこれを待つ。
	changed chan struct{}
}

var (
	_ port.EventPublisher             = (*Publisher)(nil)
	_ uiv1connect.EventServiceHandler = (*Publisher)(nil)
)

// Config は Publisher を組み立てる入力。
type Config struct {
	// Heartbeat は、ストリームの中で Heartbeat を送る間隔。0 なら DefaultHeartbeat。
	Heartbeat time.Duration
}

// New は Publisher を返す。
func New(cfg Config) *Publisher {
	if cfg.Heartbeat <= 0 {
		cfg.Heartbeat = DefaultHeartbeat
	}
	return &Publisher{
		heartbeat:  cfg.Heartbeat,
		generation: strconv.FormatInt(time.Now().UnixNano(), 36),
		changed:    make(chan struct{}),
	}
}

// Publish は port.EventPublisher を満たす。data は UTF-8 の JSON でなければならない。
func (p *Publisher) Publish(ctx context.Context, kind domain.UIEventKind, data []byte) (domain.UIEventID, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if !json.Valid(data) || !utf8.Valid(data) {
		return 0, fmt.Errorf("eventrpc publish %s: data is not valid JSON: %w", kind, domain.ErrInvalidArgument)
	}
	if kind == "" || !utf8.ValidString(string(kind)) {
		return 0, fmt.Errorf("eventrpc publish: invalid kind %q: %w", kind, domain.ErrInvalidArgument)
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

// after は、番号が after より大きいイベントと、次のイベントで閉じるチャネルと、覚えている最も古い番号（なければ最新の次）を返す。
func (p *Publisher) after(after domain.UIEventID) ([]domain.UIEvent, <-chan struct{}, domain.UIEventID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i, _ := slices.BinarySearchFunc(p.events, after, func(e domain.UIEvent, id domain.UIEventID) int {
		if e.ID <= id {
			return -1
		}
		return 1
	})
	oldest := p.last + 1
	if len(p.events) > 0 {
		oldest = p.events[0].ID
	}
	return slices.Clone(p.events[i:]), p.changed, oldest
}

// WatchEvents は uiv1connect.EventServiceHandler を満たす。最初に Heartbeat を1つ送り（クライアントが、ストリームを
// 始められたことと、始められなかったエラーを見分けるため）、after より後のイベントを順に送り、新しいイベントを待つ。
// 何も送らないまま p.heartbeat が過ぎたら Heartbeat を送る。クライアントが切れたら（ctx が終わったら）終える。
func (p *Publisher) WatchEvents(ctx context.Context, req *connect.Request[uiv1.WatchEventsRequest], stream *connect.ServerStream[uiv1.WatchEventsResponse]) error {
	after := req.Msg.GetAfter()
	cursor, sameGeneration, err := p.parseAfter(after)
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := stream.Send(heartbeat()); err != nil {
		return err
	}
	if after != "" && !sameGeneration {
		// 前の世代の、受け取っていないイベントはもう送れない。新しい世代のイベントがまだなくても、すぐに知らせる。
		_, _, oldest := p.after(cursor)
		if err := stream.Send(dropped(cursor, oldest)); err != nil {
			return err
		}
	}
	tick := time.NewTicker(p.heartbeat)
	defer tick.Stop()
	for {
		events, changed, oldest := p.after(cursor)
		// 続きの番号が、覚えている範囲より古いときは、欠けたことを知らせてから続ける。
		if (sameGeneration || cursor > 0) && oldest > cursor+1 {
			if err := stream.Send(dropped(cursor, oldest)); err != nil {
				return err
			}
			cursor = oldest - 1
		}
		for _, e := range events {
			if err := stream.Send(p.event(e)); err != nil {
				return err
			}
			cursor = e.ID
		}
		if len(events) > 0 {
			tick.Reset(p.heartbeat)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
		case <-tick.C:
			if err := stream.Send(heartbeat()); err != nil {
				return err
			}
		}
	}
}

// parseAfter は、続きの番号を返す。<世代>-<番号> が今の世代でなければ（再起動したあとなど）、
// 番号は別の数え方なので、最初から送る。sameGeneration は、今の世代の続きの指定があったか。
func (p *Publisher) parseAfter(s string) (id domain.UIEventID, sameGeneration bool, err error) {
	if s == "" {
		return 0, false, nil
	}
	gen, num, ok := strings.Cut(s, "-")
	if !ok || gen == "" {
		return 0, false, fmt.Errorf("invalid after %q: want <generation>-<number>", s)
	}
	n, err := strconv.ParseUint(num, 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("invalid after %q: %w", s, err)
	}
	if gen != p.generation {
		return 0, false, nil
	}
	return domain.UIEventID(n), true, nil
}

func (p *Publisher) event(e domain.UIEvent) *uiv1.WatchEventsResponse {
	return &uiv1.WatchEventsResponse{Message: &uiv1.WatchEventsResponse_Event{Event: &uiv1.UIEvent{
		Id:   p.cursor(e.ID),
		Kind: string(e.Kind),
		Time: commonproto.TimeToProto(e.Time),
		Data: string(e.Data),
	}}}
}

// cursor は、id のイベントに付ける id（<世代>-<番号>）を返す。
func (p *Publisher) cursor(id domain.UIEventID) string {
	return p.generation + "-" + strconv.FormatUint(uint64(id), 10)
}

func dropped(after, oldest domain.UIEventID) *uiv1.WatchEventsResponse {
	return &uiv1.WatchEventsResponse{Message: &uiv1.WatchEventsResponse_Dropped{
		Dropped: &uiv1.EventsDropped{After: uint64(after), Oldest: uint64(oldest)},
	}}
}

func heartbeat() *uiv1.WatchEventsResponse {
	return &uiv1.WatchEventsResponse{Message: &uiv1.WatchEventsResponse_Heartbeat{Heartbeat: &uiv1.Heartbeat{}}}
}
