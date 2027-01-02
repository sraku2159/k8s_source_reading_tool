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

// command は、1つのサブコマンド。
type command struct {
	name string
	// summary は、使い方の一覧に出す1行の説明。
	summary string
	run     func(ctx context.Context, args []string, stdout io.Writer) error
}

// commandGroup は、使い方の一覧で、同じ見出しの下に並べるサブコマンド。
type commandGroup struct {
	title    string
	commands []command
}

// commandGroups は、すべてのサブコマンドを、使い方の一覧に出す順に返す。
func commandGroups() []commandGroup {
	return []commandGroup{
		{"ふだん使うサブコマンド", []command{
			{upCommand, "コンテナを作ってツールを起動し、ブラウザで開く URL を表示する", func(ctx context.Context, args []string, stdout io.Writer) error {
				return runUpDown(ctx, upCommand, args, stdout, os.Stderr)
			}},
			{downCommand, "up で作ったコンテナを削除する（データは残る。-data を付けるとデータも削除する）", func(ctx context.Context, args []string, stdout io.Writer) error {
				return runUpDown(ctx, downCommand, args, stdout, os.Stderr)
			}},
			{kubeconfigCommand, "このマシンの kubectl でクラスタに接続するための kubeconfig を作り、そのパスを表示する", func(ctx context.Context, args []string, stdout io.Writer) error {
				return runKubeconfig(ctx, args, stdout, os.Stderr)
			}},
			{layoutCommand, "up が作るコンテナの構成を JSON で表示する（コンテナは作らない）", func(_ context.Context, args []string, stdout io.Writer) error {
				return runLayout(args, stdout, os.Stderr)
			}},
		}},
		{"このツールの開発に使うサブコマンド", []command{
			{localCommand, "コンテナを作らずに、コンポーネントをこのマシンで直接動かす（Kubernetes v1.37 以降は起動できない）", runLocal},
		}},
		{"up で作ったコンテナの中で自動で実行されるサブコマンド（自分で実行する必要はない）", []command{
			{backendBoxCommand, "バックエンドを動かす", func(ctx context.Context, args []string, stdout io.Writer) error {
				return runBackendBox(ctx, args, stdout, os.Stderr)
			}},
			{agentCommand, "コンポーネントのコンテナの中で、エージェントを動かす", func(ctx context.Context, args []string, stdout io.Writer) error {
				return runAgent(ctx, args, stdout, os.Stderr)
			}},
			{forksnapCommand, "「詳しく記録する関数」に指定した関数が呼ばれたときに、スナップショットを取る", func(ctx context.Context, args []string, stdout io.Writer) error {
				return runForksnap(ctx, args, os.Stdin, stdout)
			}},
		}},
	}
}

// run は、最初の引数をサブコマンドの名前とみなし、残りの引数を渡して実行する。引数がないか、最初の引数が help や -h なら、使い方を表示して
// 終わる。サブコマンドが flag.ErrHelp を返すのは、-h を受けて自分の使い方を表示したときなので、エラーにしない。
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

// usage は、使い方と、groups のサブコマンドの一覧の文を返す。
func usage(groups []commandGroup) string {
	width := 0
	for _, g := range groups {
		for _, c := range g.commands {
			width = max(width, len(c.name))
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "使い方: kaidoku-dev <サブコマンド> [オプション]\n\nふだんは、このツールのリポジトリの直下で kaidoku-dev %s を実行します。\n", upCommand)
	for _, g := range groups {
		fmt.Fprintf(&b, "\n%s:\n", g.title)
		for _, c := range g.commands {
			fmt.Fprintf(&b, "  %-*s  %s\n", width, c.name, c.summary)
		}
	}
	fmt.Fprintf(&b, "\nサブコマンドのオプションは kaidoku-dev <サブコマンド> -h で確認できます。\n")
	return b.String()
}
