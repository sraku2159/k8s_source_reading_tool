package main

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

func TestRestartListener(t *testing.T) {
	if got := restartListener(nil); got != nil {
		t.Errorf("restartListener(nil) = %v, want nil (no recording)", got)
	}
	tracing := &usecase.Tracing{}
	got := restartListener(recordingControl{tracing: tracing})
	if got != usecase.RestartListener(tracing) {
		t.Errorf("restartListener(recordingControl) = %v, want its tracing", got)
	}
}
