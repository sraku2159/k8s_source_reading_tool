package domain_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestDataHistoryWithWriter(t *testing.T) {
	at := time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)
	writer := func(source domain.SourceName, ref, commit string, minutes int) domain.DataWriter {
		return domain.DataWriter{Source: source, Ref: ref, Commit: commit, Time: at.Add(time.Duration(minutes) * time.Minute)}
	}
	newer, older := writer("kubernetes", "v1.36.0", "aaa", 0), writer("kubernetes", "v1.35.0", "bbb", 1)
	etcd := writer("etcd", "v3.6.8", "ccc", 0)
	again := writer("kubernetes", "release-1.36", "aaa", 2)
	for _, tt := range []struct {
		name string
		h    domain.DataHistory
		w    domain.DataWriter
		want domain.DataHistory
	}{
		{"no data", domain.DataHistory{}, newer, domain.DataHistory{Writers: []domain.DataWriter{newer}}},
		{"no data with leftovers", domain.DataHistory{Incomplete: true, Writers: []domain.DataWriter{newer}}, older,
			domain.DataHistory{Writers: []domain.DataWriter{older}}},
		{"data of unknown versions", domain.DataHistory{Present: true, Incomplete: true}, newer,
			domain.DataHistory{Present: true, Incomplete: true, Writers: []domain.DataWriter{newer}}},
		{"an older version keeps the newer one", domain.DataHistory{Present: true, Writers: []domain.DataWriter{etcd, newer}}, older,
			domain.DataHistory{Present: true, Writers: []domain.DataWriter{etcd, newer, older}}},
		{"the same commit again", domain.DataHistory{Present: true, Writers: []domain.DataWriter{newer, etcd, older}}, again,
			domain.DataHistory{Present: true, Writers: []domain.DataWriter{etcd, older, again}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := slices.Clone(tt.h.Writers)
			if got := tt.h.WithWriter(tt.w); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
			if !slices.Equal(tt.h.Writers, before) {
				t.Errorf("WithWriter changed the receiver: got %+v, want %+v", tt.h.Writers, before)
			}
		})
	}
}

func TestNewDataWriter(t *testing.T) {
	at := time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)
	got := domain.NewDataWriter("etcd", domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v3.6.8"}, Commit: "ccc"}, at)
	if want := (domain.DataWriter{Source: "etcd", Ref: "v3.6.8", Commit: "ccc", Time: at}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
