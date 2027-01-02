package toolsettings_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/toolsettings"
)

func TestFileKeepsTheSettings(t *testing.T) {
	f := toolsettings.File(filepath.Join(t.TempDir(), "tool-settings.json"))
	if got, err := f.Load(); err != nil || got != (toolsettings.Settings{}) {
		t.Fatalf("Load before the first Save = %+v, %v, want nothing", got, err)
	}
	for _, want := range []toolsettings.Settings{{TraceRetention: 30 * 24 * time.Hour}, {}} {
		if err := f.Save(want); err != nil {
			t.Fatal(err)
		}
		if got, err := f.Load(); err != nil || got != want {
			t.Errorf("Load = %+v, %v, want %+v", got, err, want)
		}
	}
}

func TestLoadRejectsWhatItCannotRead(t *testing.T) {
	for name, data := range map[string]string{
		"broken":       "{",
		"empty":        "",
		"newer":        `{"version": 2}`,
		"not duration": `{"version": 1, "traceRetention": "30 days"}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tool-settings.json")
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := toolsettings.File(path).Load(); err == nil {
				t.Errorf("Load = %+v, want an error", got)
			}
		})
	}
}
