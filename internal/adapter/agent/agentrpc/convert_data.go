package agentrpc

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	agentv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/agent/v1"
)

func dataWriterToProto(w domain.DataWriter) *agentv1.DataWriter {
	return &agentv1.DataWriter{Source: string(w.Source), Ref: w.Ref, Commit: w.Commit, Time: commonproto.TimeToProto(w.Time)}
}

func dataWriterFromProto(w *agentv1.DataWriter) domain.DataWriter {
	return domain.DataWriter{
		Source: domain.SourceName(w.GetSource()),
		Ref:    w.GetRef(),
		Commit: w.GetCommit(),
		Time:   commonproto.TimeFromProto(w.GetTime()),
	}
}

func dataHistoryToProto(h domain.DataHistory) *agentv1.DataHistory {
	out := &agentv1.DataHistory{Present: h.Present, Incomplete: h.Incomplete}
	for _, w := range h.Writers {
		out.Writers = append(out.Writers, dataWriterToProto(w))
	}
	return out
}

func dataHistoryFromProto(h *agentv1.DataHistory) domain.DataHistory {
	out := domain.DataHistory{Present: h.GetPresent(), Incomplete: h.GetIncomplete()}
	for _, w := range h.GetWriters() {
		out.Writers = append(out.Writers, dataWriterFromProto(w))
	}
	return out
}
