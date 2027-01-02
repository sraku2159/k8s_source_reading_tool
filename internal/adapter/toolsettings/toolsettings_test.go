package toolsettings_test

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/toolsettings"
)

func TestFileKeepsTheSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tool-settings.json")
	f := toolsettings.Open(path)
	if got, err := f.Load(); err != nil || !reflect.DeepEqual(got, toolsettings.Settings{}) {
		t.Fatalf("Load before the first Update = %+v, %v, want nothing", got, err)
	}
	for _, tt := range []struct {
		change func(*toolsettings.Settings)
		want   toolsettings.Settings
	}{
		{
			func(s *toolsettings.Settings) { s.TraceRetention = 30 * 24 * time.Hour },
			toolsettings.Settings{TraceRetention: 30 * 24 * time.Hour},
		},
		{
			func(s *toolsettings.Settings) { s.Numbers = map[string]int{"overhead-runs": 20} },
			toolsettings.Settings{TraceRetention: 30 * 24 * time.Hour, Numbers: map[string]int{"overhead-runs": 20}},
		},
		{
			func(s *toolsettings.Settings) { s.TraceRetention = 0 },
			toolsettings.Settings{Numbers: map[string]int{"overhead-runs": 20}},
		},
	} {
		if err := f.Update(tt.change); err != nil {
			t.Fatal(err)
		}
		// 起動し直したあとと同じように、開き直して読む。
		if got, err := toolsettings.Open(path).Load(); err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Load = %+v, %v, want %+v", got, err, tt.want)
		}
	}
}

func TestUpdatesAtTheSameTimeKeepEachOther(t *testing.T) {
	f := toolsettings.Open(filepath.Join(t.TempDir(), "tool-settings.json"))
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			err := f.Update(func(s *toolsettings.Settings) {
				s.Numbers = maps.Clone(s.Numbers)
				if s.Numbers == nil {
					s.Numbers = map[string]int{}
				}
				s.Numbers[strconv.Itoa(i)] = i
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got, err := f.Load(); err != nil || len(got.Numbers) != 20 {
		t.Errorf("Load = %+v, %v, want 20 numbers", got, err)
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
			f := toolsettings.Open(path)
			if got, err := f.Load(); err == nil {
				t.Errorf("Load = %+v, want an error", got)
			}
			if err := f.Update(func(s *toolsettings.Settings) { s.TraceRetention = time.Hour }); err == nil {
				t.Error("Update succeeded, want an error")
			}
			if kept, err := os.ReadFile(path); err != nil || string(kept) != data {
				t.Errorf("the file is %q, %v after the refused Update, want it kept", kept, err)
			}
			want := toolsettings.Settings{TraceRetention: time.Hour}
			if err := f.Replace(want); err != nil {
				t.Fatal(err)
			}
			if got, err := f.Load(); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("Load after Replace = %+v, %v, want %+v", got, err, want)
			}
		})
	}
}
