package file

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/traceproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	tracev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/trace/v1"
)

// codec は、1つのバージョンのファイルの中身の読み方。書くのはいつも formatVersionで、書き方は encode の関数に置く。
type codec struct {
	meta func([]byte) (meta, error)
	// step は steps.jsonl の1行を読む。バージョン 4 までは、捨てた数の通知も捨てた数のステップとして書いた。
	step   func([]byte) (storedStep, error)
	values func([]byte) (domain.StepValues, error)
	result func([]byte) (domain.TraceResult, error)
	// mark は、スナップショットのマークの1行を読む。フラグのないバージョン（2、3）では nil にし、snapshots.jsonl を読まない。
	mark func([]byte) (domain.SnapshotMark, error)
	// restart は、起動し直したマークの1行を読む。フラグのないバージョン（2、3）では nil にし、restarts.jsonl を読まない。
	restart func([]byte) (domain.RestartMark, error)
	// access は、Service へのアクセスの1行を読む。アクセスのないバージョン（2、3）では nil にし、accesses.jsonl を読まない。
	access func([]byte) (domain.TraceAccess, error)
	// loss は、捨てた数の通知の1行を読む。通知を別のファイルに書かないバージョン（2〜4）では nil にし、losses.jsonl を
	// 読まない。
	loss func([]byte) (domain.TraceLoss, error)
	// captureDeletion は、マークが指すスナップショットを消した記録の1行を読む。関数の入口のスナップショットのマークの
	// ないバージョン（2、3）では nil にし、capture-deletions.jsonl を読まず、書き足さない。
	captureDeletion func([]byte) (domain.CaptureDeletion, error)
}

// storedStep は steps.jsonl の1行。lost が nil でなければ、ステップではなく、バージョン 4 までの捨てた数のステップ。
type storedStep struct {
	step domain.Step
	lost *domain.TraceLoss
}

// withStoredSteps は、steps.jsonl の行をトレースに入れる。バージョン 4 までの捨てた数のステップは、捨てた数の通知
// （Trace.Losses）に移し、関連付けられなかった処理（TraceResult.Uncorrelated）から外す
// （docs/decisions/0032-lost-events-sum-type.md）。t は書き換えない。
func withStoredSteps(t domain.Trace, stored []storedStep) domain.Trace {
	var moved []domain.StepID
	steps := make([]domain.Step, 0, len(stored))
	losses := slices.Clone(t.Losses)
	for _, s := range stored {
		if s.lost == nil {
			steps = append(steps, s.step)
			continue
		}
		losses = append(losses, *s.lost)
		moved = append(moved, s.lost.ID)
	}
	t.Steps, t.Losses = nil, losses
	if len(steps) > 0 {
		t.Steps = steps
	}
	if len(moved) > 0 && t.Result != nil {
		r := *t.Result
		r.Uncorrelated = slices.DeleteFunc(slices.Clone(r.Uncorrelated), func(id domain.StepID) bool { return slices.Contains(moved, id) })
		if len(r.Uncorrelated) == 0 {
			r.Uncorrelated = nil // 読んだ形（なければ nil）にそろえる
		}
		t.Result = &r
	}
	return t
}

// protoStep は、api/trace/v1 の Step を読む。lost が 0 より大きければ、捨てた数のステップとして読む。
func protoStep(p *tracev1.Step) (storedStep, error) {
	if l, ok := traceproto.StepLostFromProto(p); ok {
		return storedStep{lost: &l}, nil
	}
	return storedStep{step: traceproto.StepFromProto(p)}, nil
}

// legacyStep は、バージョン 2 と 3 の domain.Step の JSON を読む。そのころの domain.Step は、捨てた数を Lost に持った。
func legacyStep(b []byte) (storedStep, error) {
	var v struct {
		domain.Step
		Lost int
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return storedStep{}, err
	}
	if v.Lost > 0 {
		return storedStep{lost: &domain.TraceLoss{ID: v.ID, Lost: domain.LostEvents{Component: v.Component, Time: v.Time, Count: v.Lost}}}, nil
	}
	return storedStep{step: v.Step}, nil
}

// codecs は、読めるバージョンごとの読み方。バージョンを上げるときは、古いバージョンを読めるならここに残し、読めないなら除く。
//
// バージョン 2 と 3 は domain の構造体を encoding/json でそのまま書いた形。バージョン 2 はバージョン 3 から domain.Value.Unreadable を
// 除いた形なので、同じ読み方で読む（すべての値を読めた値として読む）。バージョン 4 と 5 は api/trace/v1 の protojson。
// バージョン 5 はバージョン 4 に losses.jsonl を足し、捨てた数の通知をステップに書かなくした形。
var codecs = map[int]codec{
	2: legacyCodec,
	3: legacyCodec,
	4: protoCodec,
	5: withLosses(protoCodec),
	// バージョン 6 は、Header に置けなかった定義（unplaced、#786）を足した。読み方はバージョン 5 と同じ（バージョン 5 のトレースは unplaced を持たない）。
	6: withLosses(protoCodec),
	// バージョン 7 は、Header にコンポーネントごとの参照先（sources、#839）を足した。読み方は 6 と同じ（6 までのトレースは
	// sources を持たない）。
	7: withLosses(protoCodec),
}

// withLosses は、c に losses.jsonl の読み方を足したコピーを返す。
func withLosses(c codec) codec {
	c.loss = decodeProto(func(p *tracev1.Loss) (domain.TraceLoss, error) { return traceproto.LossFromProto(p), nil })
	return c
}

var protoCodec = codec{
	meta:   decodeProto(func(p *tracev1.Meta) (meta, error) { return metaFromProto(p) }),
	step:   decodeProto(protoStep),
	values: decodeProto(func(p *tracev1.ValuesLine) (domain.StepValues, error) { return valuesFromProto(p), nil }),
	result: decodeProto(func(p *tracev1.Result) (domain.TraceResult, error) { return traceproto.ResultFromProto(p), nil }),
	mark: decodeProto(func(p *tracev1.SnapshotMark) (domain.SnapshotMark, error) {
		return traceproto.SnapshotMarkFromProto(p), nil
	}),
	restart: decodeProto(func(p *tracev1.RestartMark) (domain.RestartMark, error) {
		return traceproto.RestartMarkFromProto(p), nil
	}),
	access: decodeProto(func(p *tracev1.Access) (domain.TraceAccess, error) { return traceproto.AccessFromProto(p), nil }),
	captureDeletion: decodeProto(func(p *tracev1.CaptureDeletion) (domain.CaptureDeletion, error) {
		return traceproto.CaptureDeletionFromProto(p), nil
	}),
}

var legacyCodec = codec{
	meta:   decodeJSON[meta],
	step:   legacyStep,
	values: func(b []byte) (domain.StepValues, error) { v, err := decodeJSON[valuesLine](b); return v.Values, err },
	result: decodeJSON[domain.TraceResult],
}

// readableVersions は、読める形式のバージョンを小さい順に返す。
func readableVersions() []int { return slices.Sorted(maps.Keys(codecs)) }

func decodeJSON[T any](b []byte) (T, error) {
	var v T
	err := json.Unmarshal(b, &v)
	return v, err
}

// unmarshalOptions は、同じバージョンのうちに新しい道具が足した項目を、古い道具が読み飛ばせるようにする。
var unmarshalOptions = protojson.UnmarshalOptions{DiscardUnknown: true}

// decodeProto は、protojson を P に読み、from で domain の型に直す関数を返す。
func decodeProto[P any, PP interface {
	*P
	proto.Message
}, T any](from func(PP) (T, error)) func([]byte) (T, error) {
	return func(b []byte) (T, error) {
		p := PP(new(P))
		if err := unmarshalOptions.Unmarshal(b, p); err != nil {
			var zero T
			return zero, err
		}
		return from(p)
	}
}

// marshalLine は、m を .jsonl の1行（改行を含まない JSON）にする。protojson の出力は、わざと空白の入り方を
// 揺らしてあるので、encoding/json で詰め直して、同じ中身からいつも同じバイト列を作る。
func marshalLine(m proto.Message) ([]byte, error) {
	b, err := protojson.Marshal(m)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, b); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// marshalDocument は、m を人が読みやすく整えた JSON の文書（末尾に改行）にする。整え方は marshalLine と同じ理由で
// encoding/json に任せる。
func marshalDocument(m proto.Message) ([]byte, error) {
	b, err := protojson.Marshal(m)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, b, "", "  "); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func metaToProto(m meta) (*tracev1.Meta, error) {
	h, err := traceproto.HeaderToProto(m.Header)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", err, domain.ErrInvalidArgument)
	}
	return &tracev1.Meta{
		Format:    m.Format,
		Version:   int32(m.Version),
		Id:        string(m.ID),
		CreatedAt: commonproto.TimeToProto(m.CreatedAt),
		Header:    h,
	}, nil
}

func metaFromProto(p *tracev1.Meta) (meta, error) {
	h, err := traceproto.HeaderFromProto(p.GetHeader())
	if err != nil {
		return meta{}, fmt.Errorf("header: %w: %w", err, domain.ErrInvalidArgument)
	}
	return meta{
		Format:    p.GetFormat(),
		Version:   int(p.GetVersion()),
		ID:        domain.TraceID(p.GetId()),
		CreatedAt: commonproto.TimeFromProto(p.GetCreatedAt()),
		Header:    h,
	}, nil
}
