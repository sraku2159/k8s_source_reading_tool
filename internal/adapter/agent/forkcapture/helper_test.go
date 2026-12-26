package forkcapture_test

import (
	"path/filepath"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forkcapture"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ヘルパーを起動できなければ、エラーと、nil の ForkSession を返す（中身が nil の *HelperSession を入れない）。
func TestFromHelperReturnsNilSessionOnError(t *testing.T) {
	f := forkcapture.FromHelper(&forksnap.Helper{Path: filepath.Join(t.TempDir(), "no-such-helper")})
	s, err := f.Fork(t.Context(), domain.Process{Component: "kube-controller-manager", PID: 1, BinaryPath: "/bin/true"})
	if err == nil {
		t.Fatal("Fork succeeded, want an error")
	}
	if s != nil {
		t.Errorf("session = %#v, want nil", s)
	}
}
