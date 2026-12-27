package agentrpc

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	// DefaultHeartbeat は、ストリームの中で空のメッセージを送る間隔のデフォルト（0010 の「決めたこと」の1）。
	DefaultHeartbeat = 15 * time.Second
	// DefaultHeartbeatTimeout は、何も来なければストリームが切れたとみなす長さのデフォルト。
	DefaultHeartbeatTimeout = 45 * time.Second
)

// serveAttached は、アタッチのストリーム（追跡のイベント、止まった通知など）を serveStream で送る。in がもう閉じていて、
// 送るものも残っていなければ（対象が先に終わり、前のストリームで読み終えた）、始めずに domain.ErrNotFound を返す。読み手には、求める
// たびに別のストリームが見えるので、知らせなければ、終わったのか切れたのかを見分けられず、求め直し続ける（agent.Follow）。
func serveAttached[T, R any](ctx context.Context, in <-chan T, stream *connect.ServerStream[R], every time.Duration, item func(T) (*R, error), heartbeat func() *R) error {
	select {
	case v, ok := <-in:
		if !ok {
			return toConnectError(fmt.Errorf("agent: the attachment ended and its stream has been read to the end: %w", domain.ErrNotFound))
		}
		return serveStream(ctx, []T{v}, in, stream, every, item, heartbeat)
	default:
		return serveStream(ctx, nil, in, stream, every, item, heartbeat)
	}
}

// serveStream は、in からもう受け取ってある first と、続けて in を、読み手の速さで stream に送る。最初に空のメッセージを1つ送り
// （クライアントが、ストリームを始められたことと、始められなかったエラーを見分けるため）、そのあとは every ごとに空のメッセージを送る。
// in が閉じたらストリームを終える。クライアントが切れたら（ctx が終わったら）、in を読むのをやめて終える。
//
// 途中で切れたときは、送ってまだ届いていなかったものと、in から受け取っていた1件が失われうる（クライアントは agent.Feed.Cut で知る）。
// in はアタッチの中に残るので、それ以外は次にストリームを求めた読み手が続きから読む。
func serveStream[T, R any](ctx context.Context, first []T, in <-chan T, stream *connect.ServerStream[R], every time.Duration, item func(T) (*R, error), heartbeat func() *R) error {
	send := func(v T) error {
		r, err := item(v)
		if err != nil {
			return toConnectError(err)
		}
		return stream.Send(r)
	}
	if err := stream.Send(heartbeat()); err != nil {
		return err
	}
	for _, v := range first {
		if err := send(v); err != nil {
			return err
		}
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			if err := stream.Send(heartbeat()); err != nil {
				return err
			}
		case v, ok := <-in:
			if !ok {
				return nil
			}
			if err := send(v); err != nil {
				return err
			}
			tick.Reset(every)
		}
	}
}

// followStream は、open で始めたストリームを読み、中身を読み手の速さで agent.Feed の C に流す。最初のメッセージ（サーバーは
// 空のメッセージを送る）かエラーが来るまで待ち、エラーなら domain のエラーにして返す。
//
// C は、ストリームが終わったとき、エラーが来たとき、timeout のあいだ何も来なかったとき、ctx が終わったときに閉じる。
// 読み手に渡すのを待っているあいだは、何も来なくても切れたとはみなさない（読み手が遅いと、通信のストリームの制御で
// サーバーも送れないため）。読み手は、閉じたら必要に応じてもう一度ストリームを求める（agent.API の決まり）。
// サーバーがストリームを終えたので閉じたときのほかは、送る途中のものが失われているかもしれないので、閉じた理由を Cut で返す。
//
// unwrap は、メッセージが中身なら (中身, true, nil)、空のメッセージなら (_, false, nil) を返す。変換できない
// メッセージは、ストリームを終える。
func followStream[R, T any](ctx context.Context, timeout time.Duration, open func(context.Context) (*connect.ServerStreamForClient[R], error), unwrap func(*R) (T, bool, error)) (agent.Feed[T], error) {
	sctx, cancel := context.WithCancel(ctx)
	stream, err := open(sctx)
	if err != nil {
		cancel()
		return agent.Feed[T]{}, fromCallError(sctx, err)
	}
	if !stream.Receive() {
		err := stream.Err()
		_ = stream.Close()
		cancel()
		if err == nil {
			out := make(chan T)
			close(out)
			return agent.Feed[T]{C: out}, nil
		}
		return agent.Feed[T]{}, fromCallError(sctx, err)
	}
	first := stream.Msg()
	out := make(chan T)
	var cut error // out を閉じる前に決め、閉じたあとに読む。
	go func() {
		defer cancel()
		defer func() { _ = stream.Close() }()
		defer close(out)
		watchdog := time.AfterFunc(timeout, cancel)
		defer watchdog.Stop()
		deliver := func(msg *R) bool {
			v, isItem, err := unwrap(msg)
			if err != nil {
				cut = err
				return false
			}
			if !isItem {
				return true
			}
			watchdog.Stop()
			select {
			case out <- v:
			case <-sctx.Done():
				cut = sctx.Err()
				return false
			}
			watchdog.Reset(timeout)
			return true
		}
		if !deliver(first) {
			return
		}
		for stream.Receive() {
			watchdog.Reset(timeout)
			if !deliver(stream.Msg()) {
				return
			}
		}
		cut = fromCallError(sctx, stream.Err())
	}()
	return agent.Feed[T]{C: out, Cut: func() error { return cut }}, nil
}
