// review は、PR のコードレビューの手順を1つずつ動かす。.github/workflows/claude-code-review.yml が順に呼ぶ。
//
//	review prepare  差分から視点を選び、視点ごとに読むファイルを作る（モデルも secrets も使わない）
//	review ask      視点ごとに Claude に読ませ、指摘の候補を受け取る（道具は読み取りだけ）
//	review verify   候補に付いたテストを、隔離したコンテナで動かす（secrets のないジョブで動かす）
//	review publish  結果を PR のコメントに書き、記録がたまっていれば見直しの Issue を作る
//
// 手順の間は、作業用のディレクトリ（-work）と、1行の文字列（環境変数 REVIEW と、ジョブの出力 review）で渡す。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "review:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("手順を指定してください（prepare、ask、verify、publish）")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	work := fs.String("work", "", "作業用のディレクトリ")
	repo := fs.String("repo", "", "チェックアウトした PR のディレクトリ")
	lensDir := fs.String("lens", "", "視点の指示（lens/）のディレクトリ")
	pack := fs.String("pack", "", "pack のバイナリ")
	model := fs.String("model", "sonnet", "Claude のモデル")
	goroot := fs.String("goroot", "", "Go の標準ライブラリを読ませる GOROOT")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	switch args[0] {
	case "prepare":
		return prepare(ctx, *repo, *work, *pack, os.Getenv("HEAD_SHA"), prText(os.Getenv("PR_TITLE"), os.Getenv("PR_BODY")))
	case "ask":
		return ask(ctx, *work, *lensDir, claude{model: *model, goroot: *goroot, token: os.Getenv("CLAUDE_CODE_OAUTH_TOKEN")})
	case "verify":
		return verify(ctx, *repo, *work, os.Getenv("REVIEW"))
	case "publish":
		return publish(gh, os.Getenv("REPO"), os.Getenv("PR"), os.Getenv("HEAD_SHA"), os.Getenv("REVIEW"))
	default:
		return fmt.Errorf("知らない手順です: %s", args[0])
	}
}

// setOutput は、GitHub Actions のステップの出力に name=value を足す。value は1行であること。
func setOutput(name, value string) error {
	file := os.Getenv("GITHUB_OUTPUT")
	if file == "" {
		fmt.Printf("%s=%s\n", name, value)
		return nil
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(f, "%s=%s\n", name, value); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
