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

// codec は、1つの版のファイルの中身の読み方。書くのはいつも formatVersion（版 4）で、書き方は encode の関数に置く。
type codec struct {
	meta   func([]byte) (meta, error)
	step   func([]byte) (domain.Step, error)
	values func([]byte) (domain.StepValues, error)
	result func([]byte) (domain.TraceResult, error)
	// mark は、スナップショットの印の1行を読む。印のない版（2、3）では nil にし、snapshots.jsonl を読まない。
	mark func([]byte) (domain.SnapshotMark, error)
	// restart は、起動し直した印の1行を読む。印のない版（2、3）では nil にし、restarts.jsonl を読まない。
	restart func([]byte) (domain.RestartMark, error)
	// access は、Service へのアクセスの1行を読む。アクセスのない版（2、3）では nil にし、accesses.jsonl を読まない。
	access func([]byte) (domain.TraceAccess, error)
}

// codecs は、読める版ごとの読み方。版を上げるときは、古い版を読めるならここに残し、読めないなら除く。
//
// 版 2 と 3 は domain の構造体を encoding/json でそのまま書いた形。版 2 は版 3 から domain.Value.Unreadable を
// 除いた形なので、同じ読み方で読む（すべての値を読めた値として読む）。版 4 は api/trace/v1 の protojson。
var codecs = map[int]codec{
	2: legacyCodec,
	3: legacyCodec,
	4: {
		meta:   decodeProto(func(p *tracev1.Meta) (meta, error) { return metaFromProto(p) }),
		step:   decodeProto(func(p *tracev1.Step) (domain.Step, error) { return traceproto.StepFromProto(p), nil }),
		values: decodeProto(func(p *tracev1.ValuesLine) (domain.StepValues, error) { return valuesFromProto(p), nil }),
		result: decodeProto(func(p *tracev1.Result) (domain.TraceResult, error) { return traceproto.ResultFromProto(p), nil }),
		mark: decodeProto(func(p *tracev1.SnapshotMark) (domain.SnapshotMark, error) {
			return traceproto.SnapshotMarkFromProto(p), nil
		}),
		restart: decodeProto(func(p *tracev1.RestartMark) (domain.RestartMark, error) {
			return traceproto.RestartMarkFromProto(p), nil
		}),
		access: decodeProto(func(p *tracev1.Access) (domain.TraceAccess, error) { return traceproto.AccessFromProto(p), nil }),
	},
}

var legacyCodec = codec{
	meta:   decodeJSON[meta],
	step:   decodeJSON[domain.Step],
	values: func(b []byte) (domain.StepValues, error) { v, err := decodeJSON[valuesLine](b); return v.Values, err },
	result: decodeJSON[domain.TraceResult],
}

// readableVersions は、読める形式の版を小さい順に返す。
func readableVersions() []int { return slices.Sorted(maps.Keys(codecs)) }

func decodeJSON[T any](b []byte) (T, error) {
	var v T
	err := json.Unmarshal(b, &v)
	return v, err
}

// unmarshalOptions は、同じ版のうちに新しい道具が足した項目を、古い道具が読み飛ばせるようにする。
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
