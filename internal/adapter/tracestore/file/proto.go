package file

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/traceproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	tracev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/trace/v1"
)

// バージョン 4 の中身（api/trace/v1）と domain の型のあいだの変換のうち、保存形式に固有のもの（値の行）。ほかの変換は、
// UI の API（httpapi）と共有する traceproto に置く。

func valuesLineToProto(id domain.StepID, v domain.StepValues) *tracev1.ValuesLine {
	return &tracev1.ValuesLine{Step: string(id), Values: traceproto.StepValuesToProto(v)}
}

func valuesFromProto(p *tracev1.ValuesLine) domain.StepValues {
	return traceproto.StepValuesFromProto(p.GetValues())
}
