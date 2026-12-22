package catalogpb_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestPattern(t *testing.T) {
	re, err := catalogpb.Pattern(`^v([0-9.]+)$`)
	if err != nil {
		t.Fatal(err)
	}
	if m := re.FindStringSubmatch("v1.36"); len(m) != 2 || m[1] != "1.36" {
		t.Errorf("match = %q, want 1.36", m)
	}
	for name, s := range map[string]string{
		"empty":     "",
		"too long":  "(" + strings.Repeat("a", 512) + ")",
		"broken":    "(",
		"no group":  "^v",
		"two group": "(a)(b)",
	} {
		if _, err := catalogpb.Pattern(s); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: Pattern = %v, want ErrInvalidArgument", name, err)
		}
	}
}
