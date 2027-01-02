package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/container"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/recordscopy"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 記録（ゴール、トレース、ソースの書き換え）の保存先を、Mac のディレクトリに変えること（docs/decisions/0041-records-directory.md）。
//
// up -records のディレクトリを、バックエンドのコンテナの recordsMount に見せ、その下の recordscopy.Dir を保存先にする。初めて使う
// ディレクトリなら、コンテナを作り直す前に、共有ボリュームの記録をコピーする（copyRecordsCommand を、1回だけのコンテナで動かす）。

// 記録を置くディレクトリの名前。作業用のディレクトリでも、Mac のディレクトリでも同じ。
const (
	goalsDir        = "goals"
	tracesDir       = "traces"
	editVersionsDir = "edit-versions"
)

// recordDirs は、保存先を変えるときにコピーするディレクトリ。
func recordDirs() []string { return []string{goalsDir, tracesDir, editVersionsDir} }

// recordsPath は、記録のディレクトリ name のパス。
func (e Env) recordsPath(name string) string {
	if e.RecordsDir != "" {
		return filepath.Join(e.RecordsDir, name)
	}
	return filepath.Join(e.WorkDir, name)
}

// checkRecordsDir は、指定した記録の保存先 dir があるかを確かめる。なければ作らずにエラーにする（空の保存先で始めると、記録が消えた
// ように見えるため）。空（指定なし）なら何もしない。
func checkRecordsDir(dir string) error {
	if dir == "" {
		return nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("records directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("records directory %s is not a directory: %w", dir, domain.ErrInvalidArgument)
	}
	return nil
}

// recordsChoice は、up で使う記録の保存先。
type recordsChoice struct {
	// dir は、Mac のディレクトリ（絶対パス）。空なら、共有ボリュームに置く。
	dir string
	// remembered は、-records を付けず、前の up の dir を使うこと。
	remembered bool
	// previous は、前の up で使った dir。共有ボリュームだったか、初めてなら空。
	previous string
}

// hostRecords は、Mac の上の、記録を置くディレクトリ。
func (c recordsChoice) hostRecords() string { return filepath.Join(c.dir, recordscopy.Dir) }

// chosenRecords は、前の up で使った記録の保存先を残すファイル。
func chosenRecords(state string) recordscopy.ChosenFile {
	return recordscopy.ChosenFile(filepath.Join(state, "records-dir"))
}

// chooseRecords は、up の指定と前の up から、記録の保存先を決める。-records のディレクトリがなければ作る。前の up の保存先を使うときに、
// 記録がそこになければ、空で始めずにエラーにする。
func chooseRecords(opts upOptions) (recordsChoice, error) {
	previous, err := chosenRecords(opts.state).Load()
	if err != nil {
		return recordsChoice{}, err
	}
	c := recordsChoice{previous: previous}
	switch {
	case opts.recordsInVolume:
		return c, nil
	case opts.records != "":
		if err := os.MkdirAll(opts.records, 0o700); err != nil {
			return recordsChoice{}, err
		}
		if c.dir, err = filepath.EvalSymlinks(opts.records); err != nil {
			return recordsChoice{}, err
		}
		return c, nil
	case previous == "":
		return c, nil
	}
	c.dir, c.remembered = previous, true
	if err := checkRecordsDir(c.hostRecords()); err != nil {
		return recordsChoice{}, fmt.Errorf(`前の up で使った記録の保存先 %s がありません。コンテナは変えていません。
  外付けのディスクなら、つないでからもう一度 up を打ってください。
  別の場所に移したなら、up -records <移した先> で指定してください。
  コンテナのボリュームに残っている記録（保存先を変える前のもの）に戻すなら、up -records-in-volume を付けてください。
  元のエラー: %w`, c.hostRecords(), err)
	}
	return c, nil
}

// recordsEnvironment は、記録をコピーするのに使う docker の操作。*container.Environment が満たす。
type recordsEnvironment interface {
	Run(ctx context.Context, set domain.BoxSet, t container.Task) ([]byte, error)
	Pause(ctx context.Context, set domain.BoxSet, box string) (resume func(context.Context) error, err error)
}

var _ recordsEnvironment = (*container.Environment)(nil)

// prepareRecords は、c の保存先を初めて使うなら、共有ボリュームの記録をコピーする。コピーするあいだはバックエンドを止め、失敗したら
// 動かし直して、前の記録のまま使えるようにする。どこの記録を使うかを out に書く。
func prepareRecords(ctx context.Context, c recordsChoice, env recordsEnvironment, def domain.RuntimeDefinition, out io.Writer) error {
	if c.dir == "" {
		if c.previous != "" {
			fmt.Fprintf(out, "記録の保存先: コンテナのボリューム（保存先を変える前の記録を使います。%s の記録は、そのまま残しています）\n", filepath.Join(c.previous, recordscopy.Dir))
		}
		return nil
	}
	if _, err := os.Stat(c.hostRecords()); err == nil {
		switch {
		case c.remembered:
			fmt.Fprintf(out, "記録の保存先: %s（前の up で指定したもの）\n", c.hostRecords())
		case c.dir == c.previous:
			fmt.Fprintf(out, "記録の保存先: %s\n", c.hostRecords())
		default:
			fmt.Fprintf(out, "記録の保存先: %s（前からある記録を使います。いままでの保存先の記録はコピーせず、そのまま残しています）\n", c.hostRecords())
		}
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if c.previous != "" && c.previous != c.dir {
		return fmt.Errorf("いまの記録は %[1]s にあります。%[2]s に移すには、`kaidoku-dev down` のあとで %[1]s を %[2]s に移してから、もう一度 up -records を打ってください", filepath.Join(c.previous, recordscopy.Dir), c.hostRecords())
	}
	return copyRecordsOnce(ctx, c, env, def, out)
}

// copyRecordsOnce は、バックエンドを止め、共有ボリュームの記録を c の保存先にコピーする。
func copyRecordsOnce(ctx context.Context, c recordsChoice, env recordsEnvironment, def domain.RuntimeDefinition, out io.Writer) error {
	set, box, err := backendOf(def)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "記録（ゴール、トレース、ソースの書き換え）を %s にコピーしています\n", c.hostRecords())
	resume, err := env.Pause(ctx, set, box.Name)
	if err != nil {
		return err
	}
	shared := domain.Mount{Volume: sharedVolume(box), Path: sharedDir, ReadOnly: true}
	report, err := env.Run(ctx, set, container.Task{
		Name:    copyRecordsCommand,
		Image:   box.Image,
		Mounts:  []domain.Mount{shared},
		HostDir: container.HostDir{Source: c.dir, Path: recordsMount, Writable: true},
		Command: []string{kaidokuBinary, copyRecordsCommand, "-from", path.Join(sharedDir, backendBox), "-to", recordsMount},
	})
	if err != nil {
		// 途中で止めるのと同時にコピーが終わっていても、次の up が古い記録を使わないように、コピー先を使えなくする。ctx が切れていても、
		// 止めたバックエンドは動かし直す。
		return errors.Join(
			fmt.Errorf("記録を %s にコピーできませんでした。保存先は変えず、いままでの記録をそのまま使います: %w", c.dir, err),
			recordscopy.Discard(c.dir),
			resume(context.WithoutCancel(ctx)),
		)
	}
	out.Write(report)
	return nil
}

// backendOf は、構成の定義 def から、バックエンドのコンテナと、それを置く組を返す。
func backendOf(def domain.RuntimeDefinition) (domain.BoxSet, domain.Box, error) {
	for _, set := range def.BoxSets() {
		for _, b := range set.Boxes {
			if b.Name == backendBox {
				return set, b, nil
			}
		}
	}
	return domain.BoxSet{}, domain.Box{}, fmt.Errorf("no %s box in the layout: %w", backendBox, domain.ErrNotFound)
}

// sharedVolume は、コンテナ b の sharedDir に置くボリュームの名前。
func sharedVolume(b domain.Box) string {
	for _, m := range b.Mounts {
		if m.Path == sharedDir {
			return m.Volume
		}
	}
	return ""
}

// copyRecordsCommand は、up が1回だけのコンテナで動かす、記録をコピーするサブコマンドの名前。
const copyRecordsCommand = "copy-records"

func runCopyRecords(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("kaidoku-dev "+copyRecordsCommand, flag.ContinueOnError)
	flags.SetOutput(stderr)
	from := flags.String("from", "", "コピーする記録のあるディレクトリ（必須）")
	to := flags.String("to", "", "コピー先のディレクトリ（必須）。この下に "+recordscopy.Dir+" を作る")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() > 0 || *from == "" || *to == "" {
		return fmt.Errorf("%s: -from and -to are required, and nothing else", copyRecordsCommand)
	}
	counts, err := recordscopy.Copy(*from, *to, recordDirs())
	if err != nil {
		return err
	}
	labels := map[string]string{goalsDir: "ゴール", tracesDir: "トレース", editVersionsDir: "書き換えたソース"}
	for _, c := range counts {
		fmt.Fprintf(stdout, "  %s: %d 件（%.1f MB）をコピーしました\n", labels[c.Name], c.Entries, float64(c.Bytes)/1e6)
	}
	return nil
}
