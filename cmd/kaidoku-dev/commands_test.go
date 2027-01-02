package main

import (
	"context"
	"strings"
	"testing"
)

// 引数がなければ、何も起動せずに、すべてのサブコマンドの一覧を表示して終わる。help と -h でも同じ。
func TestRunWithoutCommandPrintsTheCommands(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"-h"}, {"-help"}, {"--help"}} {
		var out strings.Builder
		if err := run(context.Background(), args, &out); err != nil {
			t.Errorf("run(%q) = %v, want nil", args, err)
		}
		if !strings.Contains(out.String(), "ふだんは、このツールのリポジトリの直下で kaidoku-dev up を実行します。") {
			t.Errorf("run(%q) printed %q, want how to start", args, out.String())
		}
		for _, name := range []string{upCommand, downCommand, kubeconfigCommand, layoutCommand, localCommand, backendBoxCommand, agentCommand, forksnapCommand} {
			if !strings.Contains(out.String(), "\n  "+name+" ") {
				t.Errorf("run(%q) printed %q, want the command %s", args, out.String(), name)
			}
		}
	}
}

func TestRunRejectsWhatIsNotACommand(t *testing.T) {
	for want, args := range map[string][]string{
		// サブコマンドを付けずにオプションだけを渡したら、起動せずに、up か local を付けるように知らせる。
		`"kaidoku-dev local -listen 127.0.0.1:0"`: {"-listen", "127.0.0.1:0"},
		`unknown command "upp"`:                   {"upp"},
		`local: unexpected arguments ["up"]`:      {localCommand, "up"},
	} {
		var out strings.Builder
		if err := run(context.Background(), args, &out); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("run(%q) = %v, want an error with %s", args, err, want)
		}
		if out.Len() > 0 {
			t.Errorf("run(%q) printed %q, want nothing", args, out.String())
		}
	}
}

func TestCommandHelpIsNotAnError(t *testing.T) {
	for _, g := range commandGroups() {
		for _, c := range g.commands {
			if err := run(context.Background(), []string{c.name, "-h"}, &strings.Builder{}); err != nil {
				t.Errorf("run(%s -h) = %v, want nil", c.name, err)
			}
		}
	}
}
