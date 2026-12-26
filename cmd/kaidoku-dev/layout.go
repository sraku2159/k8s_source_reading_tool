package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
)

// layoutCommand は、up が作るフェーズ1の構成の定義を JSON で書き出すサブコマンド。並べ方の型（layout.yaml）には
// コンテナの一覧を書かないので、組み立てた結果をこれで見る（docs/decisions/0017-runtime-layout-as-data.md の「決めたこと」の4）。
// コンテナもイメージも作らない。
const layoutCommand = "layout"

// runLayout は、組み込みのコンポーネントと up が使うイメージの名前で組み立てた構成の定義を、stdout に JSON で書く。
// JSON の項目の名前は domain.RuntimeDefinition の Go の名前で、人が見るためのもの（ファイルの形の約束ではない）。
func runLayout(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("kaidoku-dev "+layoutCommand, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "使い方: kaidoku-dev %s\n\nup が作るフェーズ1の構成の定義（コンテナ、ボリューム、ネットワーク、ポート）を JSON で書き出す。何も作らない。\n", layoutCommand)
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("kaidoku-dev %s: unexpected arguments %v", layoutCommand, fs.Args())
	}
	def, _, err := phase1(phase1ImageNames(), definitions.Set{})
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		return fmt.Errorf("kaidoku-dev %s: %w", layoutCommand, err)
	}
	_, err = fmt.Fprintf(stdout, "%s\n", b)
	return err
}
