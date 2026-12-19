# Service へのアクセスの表示の確認（main bcbf351）

- 日時: 2026-12-19（UTC 05:08 ごろ）。Mac（Apple Silicon、OrbStack）。`kaidoku-dev up` で起動し、5つのコンポーネントが running。
- 記録: `TraceService/StartRecording` で記録を始め、kubectl で Service `access-check`（ClusterIP 10.0.0.20、80 → 8080）と Pod `access-web-0`（10.244.0.5、containerPort 8080）、`access-client-0`（10.244.0.4）を作った。トレース `20261219T050802.547Z-ccf8ee7270ad`。
- アクセス: **Pod から**。Node の箱（`kaidoku-kube-proxy-0`）のエージェントが持つ `access-client-0` の network namespace に入り（`nsenter --net=/proc/<エージェント>/fd/<n>`）、ClusterIP へ curl を3回送った。箱には curl がないので、手元にあったイメージ `golang:1.27` の curl を `--pid container:kaidoku-kube-proxy-0 --privileged` のコンテナから使った。3回とも `HTTP/1.1 200 OK`、本文 `default/access-web-0`。
- 記録されたアクセス: 3件。kube-proxy で観測、hook `prerouting`、元の向き 10.244.0.4:<port> → 10.0.0.20:80、返事の向きの送り元 10.244.0.5:8080。

| ファイル | 中身 |
| --- | --- |
| `1-trace-default.png` | トレースのページ（既定）。関係する6件のステップのあとに「アクセス」の行が3つ |
| `2-trace-unrelated.png` | 「関係しない処理も出す」。行 554 と 555 のあいだに「アクセス」の行 |
| `3-read-s556-before.png` | 読む画面の「前後のステップ」（s556）。「このステップの前のアクセス」が1件 |
| `4-read-s554-after.png` | 読む画面の「前後のステップ」（s554）。「このステップの後のアクセス」が1件 |
