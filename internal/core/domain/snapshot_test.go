package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestSnapshotValidate(t *testing.T) {
	at := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	ok := domain.Snapshot{ID: "s1", TakenAt: at, Paused: 700 * time.Millisecond, Dumps: []domain.ComponentDump{
		{Component: "kube-apiserver", PID: 10, Size: 300},
		{Component: "etcd", PID: 11, Size: 60},
	}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if d, found := ok.Dump("etcd"); !found || d.PID != 11 {
		t.Errorf("Dump(etcd) = %+v, %v", d, found)
	}
	if _, found := ok.Dump("kube-scheduler"); found {
		t.Error("Dump(kube-scheduler) found a dump that is not there")
	}

	broken := map[string]func(s *domain.Snapshot){
		"no ID":          func(s *domain.Snapshot) { s.ID = "" },
		"no time":        func(s *domain.Snapshot) { s.TakenAt = time.Time{} },
		"negative pause": func(s *domain.Snapshot) { s.Paused = -time.Second },
		"no dumps":       func(s *domain.Snapshot) { s.Dumps = nil },
		"no component":   func(s *domain.Snapshot) { s.Dumps[0].Component = "" },
		"the same twice": func(s *domain.Snapshot) { s.Dumps[1].Component = s.Dumps[0].Component },
	}
	for name, breakIt := range broken {
		t.Run(name, func(t *testing.T) {
			s := ok
			s.Dumps = append([]domain.ComponentDump(nil), ok.Dumps...)
			breakIt(&s)
			if err := s.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("Validate = %v, want ErrInvalidArgument", err)
			}
		})
	}
}
