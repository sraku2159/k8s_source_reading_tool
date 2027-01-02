package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// command は、サブコマンド1つ。
type command struct {
	name string
	// summary は、使い方に出す1行の説明。
	summary string
	run     func(ctx context.Context, args []string, stdout io.Writer) error
}

// commandGroup は、使い方でまとめて出すサブコマンド。
type commandGroup struct {
	title    string
	commands []command
}

// commandGroups は、すべてのサブコマンドを、使い方に出す順に返す。
func commandGroups() []commandGroup {
	return []commandGroup{
		{"ふだん使うもの", []command{
			{upCommand, "コンテナを用意して起動する。最後に、ブラウザで開く URL を出す", func(ctx context.Context, args []string, stdout io.Writer) error {
				return runUpDown(ctx, upCommand, args, stdout, os.Stderr)
			}},
			{downCommand, "up で用意したコンテナを消す（データは残す。-data でデータも消す）", func(ctx context.Context, args []string, stdout io.Writer) error {
				return runUpDown(ctx, downCommand, args, stdout, os.Stderr)
			}},
			{kubeconfigCommand, "手元の kubectl からクラスタにつなぐ kubeconfig を作り、そのパスを出す", func(ctx context.Context, args []string, stdout io.Writer) error {
				return runKubeconfig(ctx, args, stdout, os.Stderr)
			}},
			{layoutCommand, "up が作るコンテナの並べ方を JSON で書き出す。何も作らない", func(_ context.Context, args []string, stdout io.Writer) error {
				return runLayout(args, stdout, os.Stderr)
			}},
		}},
		{"開発用", []command{
			{localCommand, "コンテナを作らずに、コンポーネントをこのマシンで直接動かす（Kubernetes v1.37 以降は起動できない）", runLocal},
		}},
		{"up がコンテナの中で使うもの（手では打たない）", []command{
			{backendBoxCommand, "バックエンドを動かす", func(ctx context.Context, args []string, stdout io.Writer) error {
				return runBackendBox(ctx, args, stdout, os.Stderr)
			}},
			{agentCommand, "コンポーネントのコンテナのエージェントを動かす", func(ctx context.Context, args []string, stdout io.Writer) error {
				return runAgent(ctx, args, stdout, os.Stderr)
			}},
			{forksnapCommand, "詳しく記録する関数のスナップショットを取る", func(ctx context.Context, args []string, stdout io.Writer) error {
				return runForksnap(ctx, args, os.Stdin, stdout)
			}},
		}},
	}
}

// run は、最初の引数の名前のサブコマンドを、残りの引数で動かす。引数がないか、-h などの使い方の求めなら、使い方を出して終わる。
// サブコマンドに -h を付けたとき（flag.ErrHelp）は、サブコマンドが使い方を出し終えているので、成功にする。
func run(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 || slices.Contains([]string{"help", "-h", "-help", "--help"}, args[0]) {
		_, err := io.WriteString(stdout, usage(commandGroups()))
		return err
	}
	for _, g := range commandGroups() {
		for _, c := range g.commands {
			if c.name != args[0] {
				continue
			}
			if err := c.run(ctx, args[1:], stdout); !errors.Is(err, flag.ErrHelp) {
				return err
			}
			return nil
		}
	}
	if strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("no command before %q: use %q to start the tool in containers, or %q to run it directly on this machine", args[0], "kaidoku-dev "+upCommand, "kaidoku-dev "+localCommand+" "+strings.Join(args, " "))
	}
	return fmt.Errorf("unknown command %q: run kaidoku-dev without arguments to list the commands", args[0])
}

// usage は、使い方の文を返す。
func usage(groups []commandGroup) string {
	width := 0
	for _, g := range groups {
		for _, c := range g.commands {
			width = max(width, len(c.name))
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "使い方: kaidoku-dev <サブコマンド> [オプション]\n\nふだんは、リポジトリの直下で kaidoku-dev %s を打ちます。\n", upCommand)
	for _, g := range groups {
		fmt.Fprintf(&b, "\n%s:\n", g.title)
		for _, c := range g.commands {
			fmt.Fprintf(&b, "  %-*s  %s\n", width, c.name, c.summary)
		}
	}
	fmt.Fprintf(&b, "\nサブコマンドのオプションは、kaidoku-dev <サブコマンド> -h で見られます。\n")
	return b.String()
}
