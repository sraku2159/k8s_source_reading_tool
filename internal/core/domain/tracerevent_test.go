package domain_test

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestTracerEventValidate(t *testing.T) {
	event := domain.Event{Probe: "p", Component: "kcm"}
	lost := domain.LostEvents{Component: "kcm", Count: 3}
	for name, tc := range map[string]struct {
		e  domain.TracerEvent
		ok bool
	}{
		"event":      {domain.TracedEvent(event), true},
		"lost":       {domain.TracerLost(lost), true},
		"neither":    {domain.TracerEvent{}, false},
		"both":       {domain.TracerEvent{Event: &event, Lost: &lost}, false},
		"zero lost":  {domain.TracerLost(domain.LostEvents{Component: "kcm"}), false},
		"minus lost": {domain.TracerLost(domain.LostEvents{Component: "kcm", Count: -1}), false},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.e.Validate()
			if tc.ok && err != nil {
				t.Errorf("Validate = %v, want nil", err)
			}
			if !tc.ok && !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("Validate = %v, want ErrInvalidArgument", err)
			}
		})
	}
}
