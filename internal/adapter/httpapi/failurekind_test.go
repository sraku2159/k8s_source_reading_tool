package httpapi_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/connecterr"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 手順の失敗が運ぶ種類の名前は、画面の API のエラーが運ぶ名前と同じ。画面は、どちらも同じ名前で理由を選ぶ。
func TestProgressFailureKindsMatchTheErrorNames(t *testing.T) {
	for _, err := range []error{domain.ErrUnfinishedStop, domain.ErrSourceUnreachable, domain.ErrNotFound} {
		k, ok := connecterr.Classify(err)
		if got := usecase.FailedProgress(usecase.StepStop, "etcd", fmt.Errorf("stop: %w", err)); !ok || string(got.ErrorKind) != k.Name {
			t.Errorf("FailedProgress(%v).ErrorKind = %q, want %q", err, got.ErrorKind, k.Name)
		}
	}
	if got := usecase.FailedProgress(usecase.StepBuild, "etcd", errors.New("exit status 2")); got.ErrorKind != "" || got.Error != "exit status 2" {
		t.Errorf("FailedProgress of another failure = %+v, want no kind", got)
	}
	both := errors.Join(domain.ErrNotFound, domain.ErrUnfinishedStop)
	if got := usecase.FailedProgress(usecase.StepStop, "", both); got.ErrorKind != usecase.FailureUnfinishedStop {
		t.Errorf("ErrorKind of two failures = %q, want the one to fix first", got.ErrorKind)
	}
}
