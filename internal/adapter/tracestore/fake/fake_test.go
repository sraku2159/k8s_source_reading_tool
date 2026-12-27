package fake_test

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

func TestContract(t *testing.T) {
	contract.RunTraceStore(t, func(t *testing.T) contract.TraceStoreFixture {
		s := fake.New()
		return contract.TraceStoreFixture{
			Store:  s,
			Reopen: func(*testing.T) port.TraceStore { return s.Reopen() },
			Break:  func(_ *testing.T, id domain.TraceID) { s.Break(id, errors.New("broken")) },
		}
	})
}
