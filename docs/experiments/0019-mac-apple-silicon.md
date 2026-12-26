# 0019 Apple Silicon の Mac（OrbStack）で記録とスナップショットが動くか

- 関係する Issue: #122（#125、#316、#356、#360、#385）
- 状態: Mac で試した（2026-12-13）。arm64 のバイナリに uprobe を付けて引数のレジスタを読むこと、フレームポインタで呼び出し元をたどること、止めてコアダンプを取り `dlv core` で読むことの3つが動いた。Delve で代える方法は要らない。`kaidoku-dev up` の6つのコンテナで、クラスタの起動、模擬の Node、Deployment の送信と記録まで通った（#360 の直しのあと）。
- 試した環境: macOS 27.2（arm64）、OrbStack（docker context `orbstack`、Docker Server `linux/arm64` 29.8.2）、VM のカーネル `7.2.12-orbstack`（BTF あり、`yama.ptrace_scope=1`、uprobe の PMU あり、コンテナの中の tracefs はマウントされていない）、Go 1.27.4。同じ VM で別の kind のクラスタも動いていた（負荷の値に少し影響している見込み）。手順は [experiments/mac-check](../../experiments/mac-check/) と [experiments/mac-up](../../experiments/mac-up/)。本人が Mac で流し、結果のファイルを `experiments/mac-check/results/` と `experiments/mac-up/results/` に置いた。

[実験 0011](0011-container-tracing.md)（コンテナの中の権限）、[0012](0012-all-frames.md)（すべてのフレーム）、[0015](0015-tracing-overhead-ebpf.md)（負荷）、[0016](0016-snapshot-e2e.md)（スナップショット）は、x86_64 の Linux の VM で試した。要件が対象とする Mac（Apple Silicon）で、同じことが動くかを確かめる。

## 比べる基準

- コンテナの中の権限の組み合わせごとに、eBPF の uprobe、Delve、gcore、`dlv core` が動くか（0011 の Linux の結果と比べる）。
- arm64 で、uprobe の当たった関数の引数（X0）を読めるか。フレームポインタで `runtime.goexit` までたどれるか。
- uprobe が1回当たるごとの負荷（0015 の x86_64 の値と比べる）。
- SIGSTOP で止めて gcore でコアダンプを取り、`dlv core` で変数と goroutine の呼び出し履歴を読めるか。
- `kaidoku-dev up` の6つのコンテナで、クラスタを起動し、Deployment を送って記録できるか。

## 案A: eBPF で記録し、gcore と dlv core でスナップショットを取る（mac-check、main `a94d905`）

### 結果

1. ビルド（`results/build.txt`）: boxagent、probecheck、spin、dlv（v1.27.2）の4つとも `ELF 64-bit LSB executable, ARM aarch64`。
2. コンテナの中の権限（`results/permissions/*.json`、`results/summary.txt` の2）: カーネルが 6.16 以上で yama が 1 のときの見込みと、すべての組み合わせで一致した。

   | 組み合わせ | eBPF | Delve | gcore | dlv core |
   | --- | --- | --- | --- | --- |
   | default | × | × | × | × |
   | bpf_perfmon | × | × | × | × |
   | ptrace | × | ○ | ○ | ○ |
   | bpf_perfmon_ptrace | × | ○ | ○ | ○ |
   | sys_admin | ○ | × | × | × |
   | seccomp_unconfined | × | × | × | × |
   | bpf_perfmon_unconfined | × | × | × | × |
   | privileged | ○ | ○ | ○ | ○ |
   | tracefs_default | × | × | × | × |
   | tracefs_perfmon | × | × | × | × |
   | tracefs_bpf_perfmon | ○ | × | × | × |

   - `bpf_perfmon` の eBPF は、uprobe の PMU を開くところ（`creating perf_uprobe PMU ... opening perf event`）で断られた。default などは map を作るところ（`operation not permitted`）で断られた。
   - tracefs をマウントすれば、CAP_BPF と CAP_PERFMON だけで uprobe が付いた（`tracefs_bpf_perfmon`）。0011 の Linux の結果と同じ。フェーズ1のコンテナ（`internal/adapter/environment/container`）はこの組み合わせで作る。
3. 引数とフレーム（`results/regs.json`）: `arch` は `arm64`、付け方は `perf_uprobe_pmu`、当たった回数は 174、エラーなし。最初の引数から読んだ `item.Gen` は 348 で、見込みの 300〜450 に入る。フレームは `main.tick → main.main → runtime.main → runtime.goexit.abi0` で、`runtime.goexit` までたどれた。
4. 負荷（`results/cost.jsonl`）: 付ける前と外したあとは 1.7〜1.8 ns/回、付けているあいだは 484.2 と 486.7 ns/回（付ける途中の3秒目は 269.2）。1回当たるごとにおよそ 480 ns。0015 の x86_64 の VM では 375 ns だった。
5. スナップショット（`results/core.txt`）: gcore でコアダンプが取れ、`dlv core` で `main.counter` が 174、`main.main` の `it` が読めた。呼び出し履歴の最後のフレームは `runtime.goexit`（`runtime/asm_arm64.s`）。runtime の一部のローカル変数は `could not find loclist entry` で読めなかった（最適化したまま入った runtime の変数。`-N -l` でビルドした main の側は読めた）。

`results/summary.txt` は、`experiments/mac-check/summary.py` で results/ から作り直せる（mac-check の README の手順 8）。

## 案A を kaidoku-dev のコンテナで通す（mac-up）

3回流した。値はすべて `experiments/mac-up/results/` の各ディレクトリから。

| 回 | main | 確かめたこと | 結果 |
| --- | --- | --- | --- |
| run1 | `a94d905` | `up`、コンテナ、UI、2回目の `up`、`down` | `up` は 7分16秒で6つのコンテナが Up（`up.txt`、`boxes.txt`）。各コンテナのエージェントが待ち受け、UI が開いた（`log-*.txt`、`ui.png`、`status.json`）。2回目の `up` は 12.6秒で、コンテナを作り直さなかった（`created-before.txt` と `created-after.txt` が同じ）。`down` のあとコンテナとボリュームとネットワークが消え、認証局は残った（このバージョンの `down` はボリュームも消していた）（`after-down.txt`） |
| run2 | `080fdfb` | クラスタの起動、Node、Lease、Deployment の送信 | 起動は約24分で4つが running（`start.txt`、ほとんどがソースの取得とビルド）。`kaidoku-node-0` が Ready、Lease が10秒おきに進んだ（`lease.txt`）。Deployment を送ると VM が kernel panic で落ちた（`orbstack-kernel-panic.txt`、#360） |
| run3 | `61bb04f`（#360 の直し、PR #366 入り） | 起動、Node、送信と記録、Pod の割り当て、コンテナの自動の再起動 | 起動は約19分半で4つが running（`start.txt`、`status-start.json`）。Lease が10秒おきに進んだ（`lease.txt`）。送信で Deployment の uid が返り、VM は落ちなかった（`submit.json`、`alive-after-submit.txt`）。トレースが1つでき、575ステップ（`traces.json`）。tracefs の uprobe のグループはコンテナごとに別の名前（`uprobe-groups.txt`）。Pod 3つが `kaidoku-node-0` で Pending（`pods.txt`）。etcd のコンテナのエージェントを落とすと、コンテナが再起動した（`restart-before.txt`、`restart-after.txt`、#356） |

- #360 の原因: tracefs の uprobe の名前にコンテナの中の PID を使っていたため、4つのコンテナが同じ名前で別の位置に uprobe を作り、カーネルが落ちた。名前をコンテナごとに変えて直した（PR #366）。Mac の OrbStack の VM はカーネルが 6.16 以上で、コンテナが CAP_SYS_ADMIN を持たないため、uprobe は PMU ではなく tracefs の道で付く。
- run3 のコンテナの自動の再起動のあと、etcd のビルドの状態が `none` に戻った（`status-after-restart.json`）。エージェントが最後に成功したビルドをメモリにだけ持っていたため。#385 で直す。etcd が止まったので、kube-controller-manager と kube-scheduler は `failed` になった（同じファイル）。

## 選んだ案と理由

案A（eBPF で記録し、gcore と `dlv core` でスナップショットを取る）を Mac でもそのまま使う。Apple Silicon の Mac（OrbStack の VM、カーネル 7.2）で、記録とスナップショットに要る3つ（uprobe と引数のレジスタ、フレームポインタでの呼び出し元、コアダンプと `dlv core`）が動き、動かない部分はなかった。

- コンテナの権限は、eBPF に tracefs と CAP_BPF・CAP_PERFMON（または CAP_SYS_ADMIN）、Delve とコアダンプに CAP_SYS_PTRACE が要る。フェーズ1のコンテナの権限は、この結果と合っている。
- uprobe 1回の負荷は arm64 で x86_64 より3割ほど大きい（約 480 ns と 375 ns）。同じ VM で別のクラスタも動いていたので、差の一部はそのせいかもしれない（推測）。

確かめていないこと:

- Docker や Mac を起動し直したときのコンテナの動き（#356 の記録 0018 にも書いた）。
- 権限で断られたときに、送信画面が理由を「権限で断られた」と出すか（#350）。Mac のコンテナは権限を持っているので、この道は通らなかった。
