package delve

import (
	"errors"
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/loadbias"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Delve が選んだアドレスに、そのままブレークポイントを置けないことが3つある。
//
//   - eBPF の入口の uprobe と同じアドレス。割り込みをカーネルの uprobe が先に受け取り、Delve は止まらない（実験 0017）。Delve は関数の名前で
//     置くとき DWARF の prologue_end のアドレスに置く（Delve v1.27.2 pkg/proc/bininfo.go:389 FirstPCAfterPrologue）。eBPF の入口の
//     uprobe は、スタックの確かめの次の命令に置く（binfo.EntryAfterStackCheck）。amd64 では prologue_end がフレームを作る命令の
//     ぶん後ろにずれるが、arm64 では同じアドレスになる（Issue #531）。forksnap が int3 を置くアドレスと同じく、その次の命令に置き直す。
//     forksnap はデバッガを付けているあいだ止めるので（agent.AttachDebug）、アドレスが同じでもぶつからない。arm64 の次の命令は、まだ
//     スタックポインタを動かす前で、引数は入口と同じレジスタにある。
//   - 中断のあとにやり直す命令の列の先頭（arm64）。止まったあとに続きを実行した直後に中断が入ると、先頭に戻って、同じ呼び出しで
//     もう一度止まりうる（コードを読んで見つけたもので、Mac では再現していない。実験 0017 の 2026-12-25 の追記）。eBPF の観測と
//     同じく、列の最後の命令に置き直す（binfo.OnceAddr）。
//   - スタックの確かめより前。スタックを伸ばしたときと、確かめで goroutine が中断されたときは、関数の先頭からやり直すので、同じ
//     呼び出しで何度も止まる。Go 1.14 までの arm64 のバイナリには prologue_end がなく、Delve は命令の並びから確かめの終わりを探すが、
//     フレームが 4KiB を超える関数では見つけられず、関数の先頭に置く（Delve v1.5.0 pkg/proc/arm64_disasm.go の prologuesARM64）。
//     eBPF の入口の uprobe と同じアドレスまで進めてから、上の2つを直す。
//
// 行で置いた観測と同じ行に、行でブレークポイントを置いたときは、どちらも同じアドレスになり、止まらない。これは置き直さず、画面で知らせる
// （実験 0017 の案A、usecase.Breakpoints）。

// stopAddr は、Delve が選んだアドレス addr（リンクしたときのもの）の代わりにブレークポイントを置くアドレスを返す。置き直さなくてよければ、
// addr を返す。関数の中にないアドレスも、そのまま返す。named は、関数の名前で置くか。行で置くときは、スタックの確かめのない関数の入口を
// 避けない（そこは文の最初の命令なので、次の命令に置くと、文を途中まで実行したあとに止まる）。
func stopAddr(bin *binfo.Binary, addr uint64, named bool) (uint64, error) {
	f, ok := bin.FuncAt(addr)
	if !ok {
		return addr, nil
	}
	entry, err := bin.EntryAfterStackCheck(f)
	if err != nil {
		return 0, err
	}
	once, err := bin.OnceAddr(f, max(addr, entry))
	if err != nil || once != entry || (!named && entry == f.Entry) {
		return once, err
	}
	next, err := bin.InsnAfter(f, entry)
	if errors.Is(err, binfo.ErrNotFound) { // 1命令だけの関数
		return once, nil
	}
	if err != nil {
		return 0, err
	}
	return bin.OnceAddr(f, next)
}

// addrMover は、ブレークポイントのアドレス（実行中のアドレス）を直す。
type addrMover interface {
	// move は、addrs を直した新しいスライスを返す。直すものがなければ、addrs と同じ中身を返す。named は、関数の名前で置くか。
	move(addrs []uint64, named bool) ([]uint64, error)
	// close は、使い終わったあとに呼ぶ。
	close()
}

// moverSource は、プロセス p に置くブレークポイントのアドレスの直し方を返す。
type moverSource func(p domain.Process) (addrMover, error)

// keepAddrs は、アドレスを変えない addrMover。
type keepAddrs struct{}

func (keepAddrs) move(addrs []uint64, _ bool) ([]uint64, error) { return addrs, nil }
func (keepAddrs) close()                                        {}

// binaryMover は、プロセスのバイナリ bin を読んで直す addrMover（stopAddr）。bias は、リンクしたときのアドレスに足すと実行中のアドレスになる値。
type binaryMover struct {
	bin  *binfo.Binary
	bias uint64
}

func (m binaryMover) move(addrs []uint64, named bool) ([]uint64, error) {
	out := slices.Clone(addrs)
	for i, a := range out {
		to, err := stopAddr(m.bin, a-m.bias, named)
		if err != nil {
			return nil, fmt.Errorf("delve: where to stop near %#x: %w", a, err)
		}
		out[i] = to + m.bias
	}
	return out, nil
}

func (m binaryMover) close() { _ = m.bin.Close() }

// moverOf は moverSource を満たす。p.BinaryPath がないとき（バイナリを読めないので eBPF の追跡も付けられない）は、アドレスを変えない
// ものを返す。
func moverOf(p domain.Process) (addrMover, error) {
	if p.BinaryPath == "" {
		return keepAddrs{}, nil
	}
	bias, err := loadbias.Of(p.PID, p.BinaryPath)
	if err != nil {
		return nil, fmt.Errorf("delve: %w", err)
	}
	bin, err := binfo.Open(p.BinaryPath)
	if err != nil {
		return nil, fmt.Errorf("delve: %w", err)
	}
	return binaryMover{bin: bin, bias: bias}, nil
}
