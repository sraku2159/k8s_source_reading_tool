package httpapi

import (
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 失敗した操作のために始めた記録を、エラーのメタデータで運ぶ見出し。画面が、記録がどうなったかを知らせるのに使う。
const (
	// failedRecordingHeader は、その操作（送信か StartRecording）のために始めた記録のトレースの ID。
	failedRecordingHeader = "Kaidoku-Failed-Recording"
	// failedRecordingStateHeader は、その記録がどうなったか（recordingState）。
	failedRecordingStateHeader = "Kaidoku-Failed-Recording-State"
)

// recordingState は、失敗した操作のために始めた記録が、どうなったか。
type recordingState string

const (
	// recordingEnded は、終わったこと。
	recordingEnded recordingState = "ended"
	// recordingIncomplete は、終わったが、終えるときにエラーが起きたこと。トレースは読めるが、完了していないことがある
	// （usecase の Recording.Stop）。
	recordingIncomplete recordingState = "incomplete"
	// recordingEnding は、待っても終わらなかったこと。
	recordingEnding recordingState = "ending"
	// recordingContinuing は、作られたかどうかが分からないので、続けていること。
	recordingContinuing recordingState = "continuing"
)

// endRecordingTimeout は、失敗した操作の記録が終わるのを待つ時間の上限。記録を終えるときは、届いたステップの関連付けと
// 保存をするので、数秒かかることがある。
const endRecordingTimeout = 10 * time.Second

// submissions は、画面の API からの送信と、送信のために始めた記録の対応を守る。失敗した送信を起点にした記録に、次に送った
// オブジェクトが入らないように、次のようにする（docs/decisions/0020-submit-when-recording-fails.md の「送信に失敗したとき」）。
//
//   - 送信は1つずつ進める。先の送信の成否が決まる前に次を送ると、断られた送信の記録に次の送信が入るため。
//   - 送信を確かに断られたら、その送信のために始めた記録だけを終える（abandon）。
//   - 作られたかどうかが分からない失敗では、その記録を続ける（keep）。
//   - 続けている記録と、終えるのを待ちきれなかった記録は覚えておき、次の送信の記録を始める前に終える（settle）。
type submissions struct {
	recording Recording
	// turn は送信の順番。容量1で、送っているあいだ値が入っている。ctx の取り消しで待つのをやめられるよう、Mutex にしない。
	turn chan struct{}
	// unfinished は、失敗した送信のために始めて、まだ終わっていないかもしれない記録。なければ空。turn を持って読み書きする。
	unfinished domain.TraceID
}

func newSubmissions(r Recording) *submissions {
	return &submissions{recording: r, turn: make(chan struct{}, 1)}
}

// wait は、先の送信が終わるのを待って、順番を取る。done で順番を返す。ctx が先に終わったら、そのエラーを返す。
func (s *submissions) wait(ctx context.Context) (done func(), err error) {
	select {
	case s.turn <- struct{}{}:
		return func() { <-s.turn }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for the submission in progress: %w", ctx.Err())
	}
}

// settle は、前の失敗した送信の記録がまだ終わっていなければ、終えて、終わるのを待つ。終わらなければ aborted を返す
// （その記録に次の送信を入れないため）。順番を取ってから呼ぶ。
func (s *submissions) settle(ctx context.Context) error {
	if s.unfinished == "" {
		return nil
	}
	// 終えるときに起きたエラーは、記録が終わっていれば、次の送信の妨げにならない。
	if ended, err := endRecording(ctx, s.recording, s.unfinished); !ended {
		return connect.NewError(connect.CodeAborted, fmt.Errorf("the recording %s of the previous failed submission has not ended: %w", s.unfinished, err))
	}
	s.unfinished = ""
	return nil
}

// outcomeUnknown は、送信先のエラー err から、オブジェクトが作られた（変わった）かどうかが分からないかを返す。確かに断られたと
// 分かるのは、domain のエラーで理由が分かるときと、送信先の実装が Rejected で示したとき。時間切れ、取り消し、つながりが切れた
// ときや、知らないエラーは、分からないとみなす（記録を続けても次の送信が始める前に終えるので、取り違えは起きない）。
func outcomeUnknown(err error) bool {
	for _, known := range []error{domain.ErrInvalidArgument, domain.ErrAlreadyExists, domain.ErrNotFound, domain.ErrNotReady} {
		if errors.Is(err, known) {
			return false
		}
	}
	var r interface{ Rejected() bool }
	return !errors.As(err, &r) || !r.Rejected()
}

// fail は、送信先のエラー err を Connect のエラーにする。確かに断られたなら、送信のために始めた記録 started（なければ空）を
// 終え（abandon）、作られたかどうかが分からなければ続ける（keep）。順番を取ってから呼ぶ。
func (s *submissions) fail(ctx context.Context, started domain.TraceID, err error) error {
	if outcomeUnknown(err) {
		return s.keep(started, err)
	}
	return s.abandon(ctx, started, err)
}

// keep は、送信のために始めた記録 started（なければ空）を続け、送信のエラー err を、記録がどうなったかと一緒に返す。
// 作られていれば、続きの処理もトレースに入る（kube-apiserver や etcd をブレークポイントで長く止めて、送信が時間切れになった
// ときなど）。記録は、いつもの条件で自動で終わるか、次の送信の前に終わる（settle）。
func (s *submissions) keep(started domain.TraceID, err error) error {
	if started == "" {
		return toConnectError(err)
	}
	if !isCurrent(s.recording, started) {
		return failedOperation(err, started, recordingEnded)
	}
	s.recording.SubmissionFailed(started, domain.SubmitFailure{Reason: err.Error(), OutcomeUnknown: true})
	s.unfinished = started
	return failedOperation(err, started, recordingContinuing)
}

// abandon は、送信のために始めた記録 started（なければ空）を終えて、送信のエラー err を、記録がどうなったかと一緒に返す。
// 送信の前から動いていた記録や、送っているあいだに本人が始めた記録は止めない。順番を取ってから呼ぶ。
//
// 記録を終えられなくても、送信のエラーの種類は変えず、理由を文に足す。
func (s *submissions) abandon(ctx context.Context, started domain.TraceID, err error) error {
	if started == "" {
		return toConnectError(err)
	}
	s.recording.SubmissionFailed(started, domain.SubmitFailure{Reason: err.Error()})
	state, err := abandonRecording(ctx, s.recording, started, err)
	if state == recordingEnding {
		s.unfinished = started
	}
	return failedOperation(err, started, state)
}

// abandonRecording は、エラー err で失敗した操作のために始めた記録 started を終えて、どうなったかを返す。操作を取り消されても、
// 記録は終える。終えられないか、終えるときにエラーが起きたら、その理由を文に足した err を返す。
func abandonRecording(ctx context.Context, r Recording, started domain.TraceID, err error) (recordingState, error) {
	ended, endErr := endRecording(context.WithoutCancel(ctx), r, started)
	switch {
	case !ended:
		return recordingEnding, fmt.Errorf("%w (the recording %s started for this request has not ended: %v)", err, started, endErr)
	case endErr != nil:
		return recordingIncomplete, fmt.Errorf("%w (the recording %s started for this request ended with an error: %v)", err, started, endErr)
	}
	return recordingEnded, err
}

// failedOperation は、操作のエラー err を、その操作のために始めた記録 started と、それがどうなったかを運ぶ Connect のエラーにする。
func failedOperation(err error, started domain.TraceID, state recordingState) error {
	ce := toConnectError(err)
	ce.Meta().Set(failedRecordingHeader, string(started))
	ce.Meta().Set(failedRecordingStateHeader, string(state))
	return ce
}

// endRecording は、トレース id の記録を終えて、終わったかを返す。err は、終わるのを待ちきれなかったか、終えるときに
// 起きたエラー（トレースを保存できなかったなど）。ほかの理由で先に終わっていたら、そのまま終わったと返す。
func endRecording(ctx context.Context, r Recording, id domain.TraceID) (ended bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, endRecordingTimeout)
	defer cancel()
	if err = r.StopTrace(ctx, id); errors.Is(err, domain.ErrNotFound) {
		err = nil
	}
	return !isCurrent(r, id), err
}

// isCurrent は、トレース id の記録の途中かを返す。
func isCurrent(r Recording, id domain.TraceID) bool {
	current, recording := r.Current()
	return recording && current == id
}
