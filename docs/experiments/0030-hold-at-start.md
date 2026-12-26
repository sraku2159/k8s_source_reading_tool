# 0030 起動してすぐ終わるプログラムに、最初の命令の前からアタッチする

- 関係する Issue: #820
- 状態: 試した（「待つ命令」の方法を選んだ。[0037](../decisions/0037-hold-at-start.md)）
- 試した環境: x86_64 は Linux 6.18.44、4 CPU、Go 1.27.5、Delve v1.27.2。arm64 は QEMU（TCG）の上の Ubuntu 24.04 のカーネル 6.8.0-71。Mac の OrbStack の中では試していない。
- 道具とデータ: [experiments/start-hold](../../experiments/start-hold/README.md)

## 確かめたこと

追跡（eBPF）とデバッガ（Delve）は、プロセスが動き出してから PID を指定してアタッチする。起動してすぐ終わるプロセスに、main の始め（パッケージの変数の初期化と `init` を含む）から間に合わせる方法はあるか。

対象は、`load`（パッケージの変数の初期化）、`setup`（`init`）、`main`、`step` を2回呼んで、終了コード 3 で終わるプログラム。アタッチには、本番と同じ `tracer/ebpf` と `delve` のパッケージを使った。

## 方法

| 名前 | 内容 |
| --- | --- |
| そのまま（`plain`） | 起動してからアタッチする。いまの動き |
| SIGSTOP（`sigstop`） | `PTRACE_TRACEME` で起動し、exec の直後の停止で、SIGSTOP を渡して ptrace を外す。SIGCONT で動かす |
| 待つ命令（`waitcode`） | `PTRACE_TRACEME` で起動し、exec の直後の停止で、「合図が来るまで短く眠ることをくり返す」命令を別のページに置き、そこから実行させて ptrace を外す。合図の値を書いて動かす |

## 結果

x86_64、20 回ずつ。

| 方法 | eBPF（PMU、tracefs） | Delve | 両方 |
| --- | --- | --- | --- |
| そのまま | 0 回（アタッチの前に終わる） | 0 回 | 0 回 |
| SIGSTOP | 20 回とも、5件のイベントがすべて届く | 0 回（ブレークポイントを置く前に動き出す） | eBPF だけ 20 回 |
| 待つ命令 | 20 回とも、5件すべて | 20 回とも `main.load` で止まる | 20 回とも、両方 |

- arm64 では「待つ命令」だけを3回ずつ動かし、eBPF、Delve、両方のどれも3回とも同じ結果になった。
- SIGSTOP で Delve が間に合わないのは、`DebugSession` がアタッチした直後に続きを実行するため。Delve は `PTRACE_ATTACH` で付き、そのあとの `PTRACE_CONT` で、SIGSTOP の停止は解ける。
- 待つ命令は、Delve が動かしても止めても待ち続ける。Delve の `Halt` や SIGSTOP と SIGCONT で眠りが途中で終わっても、合図を見直してまた眠る。
- 待つ命令は、権限のないユーザー（capability なし、`no_new_privs`、別の PID 名前空間、x86_64）でも動いた（`results/unprivileged-amd64.txt`）。自分の子を ptrace するだけだから。
- 位置独立の実行ファイル（`-buildmode=pie`）と、動的リンクの実行ファイルでも待たせられた。`hold` パッケージの `TestHoldsOtherKindsOfExecutables` で確かめている（`results/tests-amd64.txt`）。確かめたのは x86_64 だけ（arm64 の仮想マシンには `go` コマンドがなく、飛ばした）。
- 合図を送らなくても、眠った回数が上限に達すると動き出し、最後まで正しく動いた（`TestRunsAfterTheLimit`、`TestReleaseAfterTheLimitWhileRunning`。`results/tests-amd64.txt`、`results/arm64-qemu.txt`）。
- Delve が対象を止めているあいだは、待つ命令も進まない。アタッチの途中で、アタッチした側だけを強制終了すると、dlv が残り、対象は上限を過ぎても止まったままだった（レビューで再現。results/ に記録なし）。
- 道具につなげて、クラスタの起動を最初から記録しても、20 回中 20 回間に合った（`results/record-start-amd64.txt`、x86_64）。main の始めのブレークポイントで止まり、続きを実行して終了コード3で終わるまでの関数がトレースに残った。`cmd/kaidoku-dev` の `TestRecordStartOfComponentThatExitsAtOnce` で、本物の子プロセス、eBPF、Delve を画面と同じ API から動かして確かめた。Kubernetes のコンポーネントではなく、小さなプログラムで確かめている。

## 試していないほかの方法

- PID を決めずに、バイナリに uprobe を付けてから起動する: eBPF だけの方法で、Delve のブレークポイントには使えない。Delve のために待たせる方法が要るなら、eBPF もそれで足りる。
- `dlv exec` で起動する: 起動、標準出力と標準エラー出力、終了コード、停止を Delve が持つことになり、Delve を使わないときと起動のし方が分かれる。

## ほかに見つけたこと

- Delve で止まったあと、続きを実行した直後に `Detach` すると、対象が SIGTRAP で落ちた（6 回中 6 回。results/ に記録なし）。`Halt` が送る SIGTRAP が、止まっている対象に残るためと推測している。この実験の道具では、対象が終わってから外して避けた。推測のとおりだったので、#925 で直した。
