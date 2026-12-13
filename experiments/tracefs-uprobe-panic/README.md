# 同じ名前で別の位置の tracefs の uprobe を開くと、カーネルが panic する（#360）

Mac（Apple Silicon、OrbStack）で記録を始めると、OrbStack の Linux の VM がカーネルの panic で止まった件の記録です。原因はカーネルの不具合で、このツールの側は [#366](https://github.com/sraku2159/k8s_source_reading_tool/pull/366) で、tracefs の uprobe の名前を重ならないものにして回避しました。

- Issue: [#360](https://github.com/sraku2159/k8s_source_reading_tool/issues/360)
- 回避: [#366](https://github.com/sraku2159/k8s_source_reading_tool/pull/366)（`internal/adapter/tracer/ebpf/uprobe/tracefsname.go`）
- 確かめた日: 2026年12月13日。再現と、回避のあとの確認は本人が Mac で行いました。

## まとめ

- 起きたこと: 2つのコンテナが tracefs の `uprobe_events` に同じ名前で別の位置の uprobe を書き、それぞれ perf event を開くと、カーネルが `uprobe_apply` の中で NULL を参照して panic します。同じ VM のほかのコンテナもすべて止まります。
- カーネルの不具合: 有効になっているイベントに別の位置の probe を兄弟として足すとき、Linux 7.3 までのカーネルは足した probe の uprobe を登録しません（`tu->uprobe` が NULL のまま）。そのあと perf event を開くと、兄弟ごとに `uprobe_apply(tu->uprobe, ...)` を呼ぶので、NULL を参照します。
- 修正: mainline には入っています（v7.4-rc3 から）。mainline の正式版では最新の v7.3 にもまだ入っていません。stable の 7.3.7 と 6.18.66 には backport されています。7.2 系（7.2.15 まで）には入っていません。
- OrbStack: 再現したときのカーネルは `7.2.12-orbstack-00394-gbecdd6130068`（arm64）で、修正は入っていません。
- このツールの回避: tracefs の uprobe の名前を `kaidoku_<プロセスごとの乱数>/p<番号>_<作った時刻の Unix 秒>` にしました（#366）。コンテナの中の PID が同じでも名前が重ならないので、兄弟として足される経路を通りません。回避のあと、Mac で送信しても VM は落ちませんでした。

## 起きた条件

- コンポーネントのコンテナは CAP_BPF、CAP_PERFMON とホストの tracefs をもらい、CAP_SYS_ADMIN はもらいません。カーネルが 6.16 以上だと uprobe の PMU は CAP_SYS_ADMIN を求めるので、`uprobe.Auto` は tracefs の経路に切り替わります。panic の呼び出し元が `perf_uprobe_event_init` ではなく `perf_tp_event_init` なのは、このためです。
- #366 の前の名前は `kaidoku_<コンテナの中の PID>/p<番号>` でした。どのコンテナでもエージェントは同じ PID で動き、番号も 1 から数えます。tracefs はホストのカーネルに1つしかないので、送信で4つのコンテナが同時に記録を始めると、同じ名前で別のバイナリの位置に uprobe を書きます。
- 同じ名前で同じ位置なら、カーネルは `file exists` で断ります。別の位置なら、既存のイベントに兄弟として足します。panic するのは後者だけです。

## 再現の手順と結果

**この手順は VM ごと落とします。** 同じ VM のほかのコンテナ（kind のクラスタなど）も止まるので、流す前に止まってよいか確かめてください。修正の入ったカーネルでは落ちない見込みです（未確認）。

[mac-check](../mac-check/) でビルドした probecheck（[container-tracing/cmd/probecheck](../container-tracing/cmd/probecheck/)）を使いました。probecheck は tracefs の名前を `kaidoku_probecheck/p<自分の PID>` で作るので、コンテナの中の PID が同じなら名前が重なります。

1. kaidoku のコンポーネントのコンテナと同じ権限（`--cap-add BPF --cap-add PERFMON -v /sys/kernel/tracing:/sys/kernel/tracing`）のコンテナを2つ用意し、それぞれで probecheck を動かします。2つのコンテナで、probecheck の PID はどちらも 12 でした。
2. 1つ目は `spin` の `main.tick` に付けます。
3. 3秒あとに2つ目を動かします。付ける位置を変えて、2回試しました。

| 2つ目が付ける位置 | 結果 |
| --- | --- |
| 1つ目と同じ（`main.tick`） | 2つ目は `write /sys/kernel/tracing/uprobe_events: file exists` で失敗しました。1つ目は当たり続け（522回）、VM は落ちませんでした |
| 1つ目と違う（`main.main`） | VM がカーネルの panic で止まりました。2つのコンテナは `error waiting for container: unexpected EOF` で終わりました |

次は、1つ目と同じ位置に付けたときの2つ目のコンテナの probecheck の出力です。

```json
{"arch":"arm64","env":{"attach_path":"tracefs","btf_vmlinux":"yes","cap_eff":"000000c0a80425fb","kernel":"7.2.12-orbstack-00394-gbecdd6130068","perf_event_paranoid":"2","seccomp":"2","tracefs_mounted":"true","unprivileged_bpf_disabled":"2","uprobe_pmu_type":"9","yama_ptrace_scope":"1"},"failed_step":"tracefs_write_uprobe_events","error":"write /sys/kernel/tracing/uprobe_events: file exists","hits":0,"target_pid_in_box":6}
```

## results/ のファイル

上の値と下のログは、[results/](results/) のファイルから読み直せます。どのファイルも Mac の結果のブランチ（mac-results-20261213）から中身を変えずに持ってきました。ユーザー名やホームのパスは入っていません。

| ファイル | 中身 | 読み取れる値 |
| --- | --- | --- |
| `same-offset-a.txt` | 同じ位置の1つ目のコンテナ | PID 12、`hits` 522 |
| `same-offset-b.txt` | 同じ位置の2つ目のコンテナ | PID 12、`file exists`、上の JSON |
| `diff-offset-a.txt`、`diff-offset-b.txt` | 違う位置の2つのコンテナ | PID 12、`unexpected EOF` |
| `kernel-panic-probecheck.txt` | probecheck で再現したときのカーネルのログ | 下の要点の元 |
| `kernel-panic-kaidoku-dev.txt` | kaidoku-dev の送信で起きたときのカーネルのログ | `Comm: kaidoku-dev`、呼び出しの流れ |
| `alive-after-submit-61bb04f.txt`、`env-61bb04f.txt` | #366 のコミット（61bb04f）で送信したあとに動いていたコンテナと、そのときの環境 | 送信のあともコンポーネントのコンテナと kind のクラスタが動いている |

値は各ファイルをそのまま読んだもので、計算はしていません。次のことは results/ だけでは確かめきれません。

- 2つ目を3秒あとに動かしたこと: results/ に記録なし。
- 違う位置のときに VM が panic したこと: `diff-offset-*.txt` の `unexpected EOF` と `kernel-panic-probecheck.txt` のログから読み取れます。ただし、2つが同じ回のものだと示す時刻はありません（カーネルのログは VM の起動からの秒数だけです）。
- 回避のあと VM が落ちなかったこと: 本人が Mac で確かめました。results/ にあるのは、送信のあとに動いていたコンテナの一覧だけです。

## カーネルのログ（要点）

OrbStack の `vmgr.log` から抜き出しました。kaidoku-dev で起きたとき（`Comm: kaidoku-dev`）も、probecheck で再現したときも、呼び出しの流れは同じでした。下は probecheck で再現したときのものです。

```
[  418.648051] [0000000000000020] pgd=080000019a410403, p4d=080000019a410403, pud=080000019a77c403, pmd=08000001280fa403, pte=0000000000000000
[  418.648077] Internal error: Oops: 0000000096000007 [#1]  SMP
[  418.648190] CPU: 9 UID: 0 PID: 5652 Comm: probecheck Not tainted 7.2.12-orbstack-00394-gbecdd6130068 #1 PREEMPTLAZY
[  418.648206] Hardware name: orbstack,virt (DT)
[  418.648228] pc : down_write+0x2c/0x78
[  418.648259] lr : uprobe_apply+0x30/0x160
[  418.648491] x2 : 0000000000000001 x1 : ffff00012e07e7d8 x0 : 0000000000000020
[  418.648491] Call trace:
[  418.648496]  down_write+0x2c/0x78 (P)
[  418.648507]  uprobe_apply+0x30/0x160
[  418.648517]  trace_uprobe_register+0x120/0x1d0
[  418.648545]  perf_trace_event_init+0x78/0x2d8
[  418.648558]  perf_trace_init+0xb0/0xd8
[  418.648566]  perf_tp_event_init+0x30/0x68
[  418.648590]  perf_try_init_event+0x58/0x248
[  418.648605]  perf_event_alloc+0x434/0xa30
[  418.648617]  __arm64_sys_perf_event_open+0x3e4/0x968
[  418.648729] Kernel panic - not syncing: Oops: Fatal exception
```

`down_write` に渡された番地が `0x20` です。v7.2 の `struct uprobe` では `register_rwsem` が先頭から `0x20` の位置にあります（`rb_node` の 24 バイトと `refcount_t` の 4 バイトのあと、8 バイトに揃える）。つまり `uprobe_apply` に NULL の uprobe が渡され、`&uprobe->register_rwsem` を `down_write` したところで落ちています。

## カーネルの中で何が起きているか

v7.2 の [`kernel/trace/trace_uprobe.c`](https://github.com/torvalds/linux/blob/v7.2/kernel/trace/trace_uprobe.c) を読んだ結果です。

1. 1つ目のコンテナが perf event を開くと、`probe_event_enable` がイベントを有効にし、イベントにつながる各 probe の uprobe を `trace_uprobe_enable` で登録します。
2. 2つ目のコンテナが同じ名前で別の位置の probe を書くと、`append_trace_uprobe` が既存のイベントに兄弟として足します。v7.2 では足すだけで、イベントが有効でも uprobe を登録しません。足した probe の `tu->uprobe` は NULL のままです。
3. 2つ目のコンテナが perf event を開くと、`probe_event_enable` はイベントがもう有効なので、登録をせずに戻ります。続く `uprobe_perf_open` は兄弟ごとに `uprobe_apply(tu->uprobe, &tu->consumer, true)` を呼ぶので、2. で足した probe のところで NULL を参照します。

修正のあとの `append_trace_uprobe`（[master](https://github.com/torvalds/linux/blob/master/kernel/trace/trace_uprobe.c)）は、足す先のイベントが有効なら、その場で `trace_uprobe_enable` を呼んで uprobe を登録します。登録に失敗したら兄弟から外します。

```c
	/* Append to existing event */
	ret = trace_probe_append(&tu->tp, &to->tp);
	if (ret)
		return ret;

	if (trace_probe_is_enabled(&tu->tp)) {
		ret = trace_uprobe_enable(tu,
			trace_probe_test_flag(&tu->tp, TP_FLAG_PROFILE) ?
			uprobe_perf_filter : NULL);
		if (ret) {
			trace_probe_unlink(&tu->tp);
			return ret;
		}
	}
```

同じ時期に、有効なイベントにつながる probe を消そうとすると `-EBUSY` を返す変更も入っています（`unregister_trace_uprobe`。同じコミットかは確かめていません）。

## 修正が入った版

`kernel/trace/trace_uprobe.c` の各タグの中身を見て、上の `append_trace_uprobe` の形になっているかで判断しました。mainline は [torvalds/linux](https://github.com/torvalds/linux) の、stable は [gregkh/linux](https://github.com/gregkh/linux) のタグです（どちらも kernel.org の git のミラー）。

| 系列 | 修正のない最後の版 | 修正の入った最初の版 |
| --- | --- | --- |
| mainline | v7.4-rc2（正式版は v7.3 まで、すべてなし） | v7.4-rc3（正式版はまだない） |
| stable 7.3 | v7.3.6 | v7.3.7 |
| stable 6.18 | v6.18.65 | v6.18.66 |
| stable 7.2 | v7.2.15（調べた時点の最新） | なし |
| OrbStack | 7.2.12-orbstack | なし |

調べた時点（2026年12月13日）で、mainline の master は v7.4-rc6 でした。

次のことは確かめていません。

- 修正のコミットの ID と題名。kernel.org の git、lore.kernel.org、cdn.kernel.org の変更履歴が、調べた環境から開けなかったためです。分かったらここに足します。
- 修正の入ったカーネルで、上の再現の手順が panic しないこと。

## OrbStack への報告

報告しないことにしました（本人が決めました。#360）。

## 記録

比べた案と選んだ理由は [docs/experiments/0023](../../docs/experiments/0023-tracefs-uprobe-panic.md) にまとめました。
