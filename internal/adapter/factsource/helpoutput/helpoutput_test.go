package helpoutput_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/helpoutput"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// refuseEnv があれば、このテストのバイナリは、環境変数がないと何もしないコンポーネントの代わりをする。
const refuseEnv = "KAIDOKU_HELPOUTPUT_REFUSE"

func TestMain(m *testing.M) {
	if os.Getenv(refuseEnv) != "" {
		fmt.Println("on unsupported platform")
		fmt.Fprintln(os.Stderr, "exiting")
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func newSource(t *testing.T, path string) helpoutput.Source {
	t.Helper()
	s, err := helpoutput.New(func(context.Context, domain.FactTarget) (string, error) { return path, nil })
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// 終了コードが 0 でなくても、標準出力と標準エラーの答えを返す。
func TestContract(t *testing.T) {
	contract.RunFactSource(t, func(t *testing.T) contract.FactSourceFixture {
		t.Setenv(refuseEnv, "1")
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		return contract.FactSourceFixture{
			Source:  newSource(t, self),
			Target:  domain.FactTarget{Component: "component"},
			Present: map[domain.FactKey]string{domain.FactHelpOutput: "on unsupported platform\nexiting\n"},
			Absent:  []domain.FactKey{domain.NewFactKey(domain.FactHelp, "other")},
		}
	})
}

func TestErrors(t *testing.T) {
	if _, err := helpoutput.New(nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New(nil) = %v, want ErrInvalidArgument", err)
	}
	missing := filepath.Join(t.TempDir(), "component")
	s := newSource(t, missing)
	var unknown *domain.UnknownError
	if _, err := s.Facts(t.Context(), domain.FactTarget{Component: "component"}, []domain.FactKey{domain.FactHelpOutput}); !errors.Is(err, domain.ErrNotReady) || !errors.As(err, &unknown) || unknown.Cause != domain.UnknownNotBuilt {
		t.Errorf("Facts before the build = %v, want ErrNotReady with the cause %q", err, domain.UnknownNotBuilt)
	} else if want := "help output: component is not built yet (" + missing + "): " + domain.ErrNotReady.Error(); err.Error() != want {
		t.Errorf("Facts before the build = %q, want %q", err, want)
	}
}
