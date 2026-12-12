package claudecli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/glossary"
	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/units"
)

// 利用者の設定、CLAUDE.md、hooks、MCP、ツールが訳文に混ざらないためのフラグがそろっていること。
func TestArgsIsolate(t *testing.T) {
	args := Args("haiku", "/tmp/system.md")
	if slices.Contains(args, "--bare") {
		t.Error("--bare needs ANTHROPIC_API_KEY and cannot use the subscription login")
	}
	pairs := map[string]string{
		"--model":              "haiku",
		"--setting-sources":    "",
		"--system-prompt-file": "/tmp/system.md",
		"--tools":              "",
		"--output-format":      "json",
	}
	for flag, want := range pairs {
		i := slices.Index(args, flag)
		if i < 0 || i+1 >= len(args) || args[i+1] != want {
			t.Errorf("%s: want %q in %q", flag, want, args)
		}
	}
	for _, flag := range []string{"-p", "--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence", "--json-schema", "--settings"} {
		if !slices.Contains(args, flag) {
			t.Errorf("missing %s", flag)
		}
	}
	// --disallowedTools "*" は StructuredOutput ツールも外し、構造化した出力が返らなくなる。
	if slices.Contains(args, "--disallowedTools") {
		t.Error("--disallowedTools must not be used with --json-schema")
	}
	var settings map[string]any
	if err := json.Unmarshal([]byte(args[slices.Index(args, "--settings")+1]), &settings); err != nil {
		t.Fatal(err)
	}
	if settings["disableAllHooks"] != true {
		t.Errorf("settings = %v", settings)
	}
	if !slices.Contains(Env, "CLAUDE_CODE_DISABLE_CLAUDE_MDS=1") || !slices.Contains(Env, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1") {
		t.Errorf("Env = %v", Env)
	}
	var schema map[string]any
	if err := json.Unmarshal([]byte(Schema), &schema); err != nil {
		t.Fatalf("schema is not JSON: %v", err)
	}
}

func TestSystemPromptEmbedsGlossary(t *testing.T) {
	g, err := glossary.Parse(strings.NewReader("(?i)\\bclusters?\\b\tクラスター\tクラスタ!ー\n"))
	if err != nil {
		t.Fatal(err)
	}
	got := SystemPrompt("前\n{{GLOSSARY}}\n後", g)
	want := "前\n| 英語 | 訳語 | 使わない訳語 |\n| --- | --- | --- |\n| clusters? | クラスター | クラスタ（後ろに「ー」が続かないもの） |\n後"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestValidate(t *testing.T) {
	in := NewInput([]units.Unit{{ID: "a", Text: "x"}, {ID: "b", Text: "y"}})
	if in.Items[0].Keep == nil {
		t.Error("keep must be an empty list, not null")
	}
	if err := Validate(in, []units.Translation{{ID: "b"}, {ID: "a"}}); err != nil {
		t.Error(err)
	}
	for _, bad := range [][]units.Translation{
		{{ID: "a"}},
		{{ID: "a"}, {ID: "a"}},
		{{ID: "a"}, {ID: "c"}},
	} {
		if err := Validate(in, bad); err == nil {
			t.Errorf("want error for %v", bad)
		}
	}
}
