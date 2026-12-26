// Package sandboxnet は、模擬する Node の Box の中で、Pod のサンドボックスを network namespace で作る
// agent.SandboxAPI の実装（docs/decisions/0024-pod-sandbox-and-node-runtime.md の決めること1の案A、
// docs/experiments/0025-service-access.md の手順）。Linux でだけ動く。
//
// サンドボックスごとに、名前のない network namespace を作り、veth の片側（eth0）を入れて、Node の podCIDR から
// 配った IP を /32 で置く。Pod の側の経路は 169.254.1.1 を通るデフォルトの経路にし、Node の側の veth に 169.254.1.1 を
// 置いて ARP に答える（proxy_arp の sysctl を書かずに済むため。Box の /proc/sys は書けないことが多い）。Node の側には
// Pod の IP への経路を veth に向けて足す。Pod のポートでは、エージェントの中で待ち受けを開き、Pod の名前
// （namespace/name）を返す。TCP は HTTP で返し、UDP は届いたデータグラムに返す。SCTP のポートは待ち受けない。
//
// Box の中で使うには CAP_NET_ADMIN と CAP_SYS_ADMIN（setns）が要る。Pod から Pod へ Service を通して届けるには、
// Box の net.ipv4.ip_forward を 1 にしておく（Box を作るときに指定する）。
package sandboxnet
