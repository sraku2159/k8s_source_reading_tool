# Service へのアクセスの確認（main c97a2fb）

- 2026-12-19（UTC 07:20〜07:33）。Mac（Apple Silicon、OrbStack）。`kaidoku-dev up`、5つのコンポーネントが running。
- 手順1〜3（iptables）: トレース `20261219T072207.590Z-e41546721f08`。Deployment `web`（2 Pod、8080）を送り、`kubectl expose deployment web --port 80 --target-port 8080`（ClusterIP 10.0.0.67）。Pod `access-client`（10.244.0.4）の network namespace から ClusterIP へ curl を3回（3回とも 200）。
- 手順5（nftables）: トレース `20261219T073146.035Z-191ac97ec13e`（ClusterIP 10.0.0.139）。

| ファイル | 中身 |
| --- | --- |
| `1-trace-default-accesses.png` | トレースのページ（デフォルト）。最後の関係するステップ 667 の後に「アクセス」の行が3つ |
| `1-trace-default-uncorrelated-pod-status.png` | 同じページの「関連付けられなかった処理」。web の Pod の pod-status-update（230、243）が入っている |
| `2-read-s667-neighbors.png` | 読む画面 s667 の「前後のステップ」。「このステップの後のアクセス」が3件 |
| `3-trace-unrelated-proxy-row.png` | 「関係しない処理も出す」。668 に kube-proxy の writeServiceToEndpointRules（関係しない） |
| `3-step-s668-proxy-rules-write.png` | s668 のステップのページ。キー service-port tcp/10.0.0.67:80、service-access でアクセス3件につながる |
| `3-read-s668-variables.png` | 読む画面 s668 の変数。svcPortNameString "default/web"、svcInfo は読めない |
| `5-nftables-step-s591.png` | nftables のモードの s591（writeServiceToEndpointDNATs）。service-access でアクセス3件につながる |
