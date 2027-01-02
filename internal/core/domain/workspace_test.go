package domain_test

import (
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestWorkspaceModules(t *testing.T) {
	for _, tc := range []struct {
		name, work string
		want       []string
	}{
		{"block", "go 1.26.0\n\ntoolchain go1.26.10\n\nuse (\n\t.\n\t./api // comment\n\t./client/pkg\n)\n\nreplace (\n\texample.com/a => ./b\n)\n", []string{"", "api", "client/pkg"}},
		{"single lines", "go 1.26.0\nuse ./server\nuse \"./tools\"\n", []string{"server", "tools"}},
		{"outside the repository", "use (\n\t../other\n\t/abs\n\t./api\n)\n", []string{"api"}},
		{"no use", "go 1.26.0\n", nil},
		{"empty", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := domain.WorkspaceModules([]byte(tc.work)); !slices.Equal(got, tc.want) {
				t.Errorf("WorkspaceModules = %q, want %q", got, tc.want)
			}
		})
	}
}
