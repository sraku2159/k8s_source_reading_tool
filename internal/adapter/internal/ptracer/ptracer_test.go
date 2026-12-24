package ptracer

import (
	"os"
	"testing"
)

func TestTracerPID(t *testing.T) {
	for _, tt := range []struct {
		name, status string
		want         int
	}{
		{"traced", "Name:\tkube-controller\nState:\tZ (zombie)\nTracerPid:\t276\nUid:\t0\t0\t0\t0\n", 276},
		{"not traced", "Name:\tsleep\nTracerPid:\t0\n", 0},
		{"no line", "Name:\tTracerPid:\n", 0},
		{"broken value", "TracerPid:\tx\n", 0},
		{"empty", "", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := tracerPID(tt.status); got != tt.want {
				t.Errorf("tracerPID = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestTracerString(t *testing.T) {
	for _, tt := range []struct {
		tracer Tracer
		want   string
	}{
		{Tracer{PID: 276, Name: "dlv"}, "process 276 (dlv)"},
		{Tracer{PID: 276}, "process 276"},
	} {
		if got := tt.tracer.String(); got != tt.want {
			t.Errorf("String() = %q, want %q", got, tt.want)
		}
	}
}

func TestOfAProcessWithoutATracer(t *testing.T) {
	if got, ok := Of(os.Getpid()); ok {
		t.Skipf("the test itself is traced by %s", got)
	}
	if got, ok := Of(1 << 30); ok {
		t.Errorf("Of(no such process) = %v, want none", got)
	}
}
