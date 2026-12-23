package httpapi

import (
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 送信に失敗したので終えた記録を、誤りのメタデータで運ぶ見出し。画面が、記録がどうなったかを知らせるのに使う。
const (
	// failedRecordingHeader は、その送信のために始めた記録のトレースの ID。
	failedRecordingHeader = "Kaidoku-Failed-Recording"
	// failedRecordingStateHeader は、その記録がどうなったか（recordingState）。
	failedRecordingStateHeader = "Kaidoku-Failed-Recording-State"
)

// recordingState は、送信に失敗したので終えるよう求めた記録が、どうなったか。
type recordingState string

const (
	// recordingEnded は、終わったこと。
	recordingEnded recordingState = "ended"
	// recordingIncomplete は、終わったが、終えるときに誤りが起きたこと。トレースは読めるが、完了していないことがある
	// （usecase の Recording.Stop）。
	recordingIncomplete recordingState = "incomplete"
	// recordingEnding は、待っても終わらなかったこと。
	recordingEnding recordingState = "ending"
)

// endRecordingTimeout は、失敗した送信の記録が終わるのを待つ時間の上限。記録を終えるときは、届いたステップの関連付けと
// 保存をするので、数秒かかることがある。
const endRecordingTimeout = 10 * time.Second

// submissions は、画面の API からの送信と、送信のために始めた記録の対応を守る。失敗した送信を起点にした記録に、次に送った
// オブジェクトが入らないように、次のようにする（docs/decisions/0020-submit-when-recording-fails.md の「送信に失敗したとき」）。
//
//   - 送信は1つずつ進める。先の送信の成否が決まる前に次を送ると、断られた送信の記録に次の送信が入るため。
//   - 送信に失敗したら、その送信のために始めた記録だけを終える（abandon）。
//   - 終えるのを待ちきれなかった記録は覚えておき、次の送信の記録を始める前に、終わるのを待つ（settle）。
type submissions struct {
	recording Recording
	// turn は送信の順番。容量1で、送っているあいだ値が入っている。ctx の取り消しで待つのをやめられるよう、Mutex にしない。
	turn chan struct{}
	// unfinished は、終えるよう求めたが、まだ終わっていない記録。なければ空。turn を持って読み書きする。
	unfinished domain.TraceID
}

func newSubmissions(r Recording) *submissions {
	return &submissions{recording: r, turn: make(chan struct{}, 1)}
}

// wait は、先の送信が終わるのを待って、順番を取る。done で順番を返す。ctx が先に終わったら、その誤りを返す。
func (s *submissions) wait(ctx context.Context) (done func(), err error) {
	select {
	case s.turn <- struct{}{}:
		return func() { <-s.turn }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for the submission in progress: %w", ctx.Err())
	}
}

// settle は、前の失敗した送信の記録がまだ終わっていなければ、終わるのを待つ。終わらなければ aborted を返す
// （その記録に次の送信を入れないため）。順番を取ってから呼ぶ。
func (s *submissions) settle(ctx context.Context) error {
	if s.unfinished == "" {
		return nil
	}
	// 終えるときに起きた誤りは、記録が終わっていれば、次の送信の妨げにならない。
	if ended, err := s.end(ctx, s.unfinished); !ended {
		return connect.NewError(connect.CodeAborted, fmt.Errorf("the recording %s of the previous failed submission has not ended: %w", s.unfinished, err))
	}
	s.unfinished = ""
	return nil
}

// abandon は、送信の誤り err を Connect の誤りにする。送信のために始めた記録 started があれば（なければ空）、それを終えて、
// どうなったかを failedRecordingHeader と failedRecordingStateHeader で運ぶ。送信の前から動いていた記録や、送っているあいだに本人が始めた記録は止めない。
// 順番を取ってから呼ぶ。
//
// 作られたかどうかが分からない失敗（時間切れや、送信の取り消し）でも終える。残すと、次に送ったオブジェクトが、失敗した送信を
// 起点にした記録に入る。そこまでに届いたステップは、トレースに残る。
//
// 記録を終えられなくても、送信の誤りの種類は変えず、理由を文に足す。
func (s *submissions) abandon(ctx context.Context, started domain.TraceID, err error) error {
	if started == "" {
		return toConnectError(err)
	}
	// 送信を取り消されても、記録は終える。
	ended, endErr := s.end(context.WithoutCancel(ctx), started)
	state := recordingEnded
	switch {
	case !ended:
		state, s.unfinished = recordingEnding, started
		err = fmt.Errorf("%w (the recording %s started for this submission has not ended: %v)", err, started, endErr)
	case endErr != nil:
		state = recordingIncomplete
		err = fmt.Errorf("%w (the recording %s started for this submission ended with an error: %v)", err, started, endErr)
	}
	ce := toConnectError(err)
	ce.Meta().Set(failedRecordingHeader, string(started))
	ce.Meta().Set(failedRecordingStateHeader, string(state))
	return ce
}

// end は、トレース id の記録を終えて、終わったかを返す。err は、終わるのを待ちきれなかったか、終えるときに
// 起きた誤り（トレースを保存できなかったなど）。
// ほかの理由で先に終わっていたら、そのまま終わったと返す。
func (s *submissions) end(ctx context.Context, id domain.TraceID) (ended bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, endRecordingTimeout)
	defer cancel()
	if err = s.recording.StopTrace(ctx, id); errors.Is(err, domain.ErrNotFound) {
		err = nil
	}
	current, recording := s.recording.Current()
	return !recording || current != id, err
}
