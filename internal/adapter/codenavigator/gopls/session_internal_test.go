package gopls

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestProgressTitlesEnded(t *testing.T) {
	var p progressTitles // ゼロ値で使える
	steps := []struct {
		params string
		want   string
	}{
		{`{"token":"a","value":{"kind":"begin","title":"Setting up workspace"}}`, ""},
		{`{"token":1,"value":{"kind":"begin","title":"Indexing"}}`, ""},
		{`{"token":"a","value":{"kind":"report"}}`, ""},
		{`{"token":1,"value":{"kind":"end"}}`, "Indexing"},
		{`{"token":"a","value":{"kind":"end"}}`, "Setting up workspace"},
		{`{"token":"unknown","value":{"kind":"end"}}`, ""},
		{`not json`, ""},
	}
	for i, s := range steps {
		if got := p.ended(json.RawMessage(s.params)); got != s.want {
			t.Errorf("step %d %s: ended = %q, want %q", i, s.params, got, s.want)
		}
	}
}

func TestConfigurationReply(t *testing.T) {
	settings := goplsSettings(Config{GOOS: "linux", BuildTags: []string{"a", "b"}})
	want := map[string]any{"env": map[string]string{"GOOS": "linux"}, "buildFlags": []string{"-tags=a,b"}, "semanticTokens": true}
	if !reflect.DeepEqual(settings, want) {
		t.Errorf("settings = %v, want %v", settings, want)
	}
	got := configurationReply(json.RawMessage(`{"items":[{"section":"gopls"},{}]}`), settings)
	if len(got) != 2 || !reflect.DeepEqual(got[0], settings) || !reflect.DeepEqual(got[1], settings) {
		t.Errorf("reply = %v", got)
	}
	if got := configurationReply(json.RawMessage(`bad`), settings); len(got) != 0 {
		t.Errorf("reply to bad params = %v, want empty", got)
	}
}
