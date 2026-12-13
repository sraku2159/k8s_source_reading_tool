package main

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// Node の模擬の維持が失敗し始めたら警告を、戻ったら知らせをログに出す。
func TestLogNodeChange(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	logNodeChange(log)(errors.New("connection refused"))
	logNodeChange(log)(nil)
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "level=WARN") || !strings.Contains(lines[0], "connection refused") ||
		!strings.Contains(lines[1], "level=INFO") || !strings.Contains(lines[1], "recovered") {
		t.Errorf("log = %q, want a warning with the error, then a recovery", buf.String())
	}
}
