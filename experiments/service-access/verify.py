"""results/ のデータから、実験 #530 の結論を確かめ直す。

確かめること（モードごと）:
1. natwatch（カーネルの conntrack）が示した届いた Pod が、Pod の代わりのサーバー自身の答え（access.txt）と一致する。
   正しさの根拠は、サーバーが返した名前（natwatch の入力とは別の観測）。
2. 届いた Pod の IP から、kube-proxy と同じ計算でルールの名前を作ると、rules.txt にそのルールがある。
   iptables: KUBE-SEP-<sha256(サービスのポートの名前 + プロトコル + endpoint) の base32 の先頭16字>
   nftables: service-<sha256("ns/名前/プロトコル/ポート名") の base32 の先頭8字>-ns/名前/プロトコル/ポート名
3. iptables の TRACE（netfilter 自身の観測）で当たった KUBE-SEP のルールが、そのときサーバーが返した名前と一致する。

使い方: python3 -I verify.py [--mutate]
--mutate は Pod の IP と名前の対応を入れ替え、確かめが落ちることを見る。
"""
import base64, hashlib, json, pathlib, re, sys

HERE = pathlib.Path(__file__).resolve().parent
RES = HERE / "results"
POD_OF_IP = {"10.244.0.11": "pod-a", "10.244.0.12": "pod-b"}
if "--mutate" in sys.argv:
    POD_OF_IP = {"10.244.0.11": "pod-b", "10.244.0.12": "pod-a"}


def b32(s, n):
    return base64.b32encode(hashlib.sha256(s.encode()).digest()).decode()[:n]


def sep_chain(endpoint):  # pkg/proxy/iptables/proxier.go servicePortEndpointChainName
    return "KUBE-SEP-" + b32("default/web:http" + "tcp" + endpoint, 16)


def nft_service_chain():  # pkg/proxy/nftables/proxier.go servicePortChainNameBase
    name = "default/web/tcp/http"
    return "service-" + b32(name, 8) + "-" + name


def check_mode(mode):
    d = RES / mode
    answers = [l.split(": ", 1)[1].strip() for l in (d / "access.txt").read_text().splitlines()]
    events = [json.loads(l) for l in (d / "natwatch.jsonl").read_text().splitlines()]
    tcp = [e for e in events if e["proto"] == 6]
    assert len(tcp) == len(answers), f"{mode}: アクセス {len(answers)} 件に対し TCP のイベント {len(tcp)} 件"
    rules = (d / "rules.txt").read_text()
    for i, (ans, ev) in enumerate(zip(answers, tcp)):
        want_hook = "output" if i % 2 == 0 else "prerouting"  # access.txt は node、pod-c の順
        assert ev["hook"] == want_hook, f"{mode} #{i}: フック {ev['hook']}"
        assert ev["original"].endswith("-> 10.96.0.100:80"), f"{mode} #{i}: 元の宛先 {ev['original']}"
        ep = ev["reply"].split(" -> ")[0]
        ip = ep.split(":")[0]
        assert POD_OF_IP.get(ip) == ans, f"{mode} #{i}: conntrack は {ip}、サーバーの答えは {ans}"
        if mode == "iptables":
            chain = sep_chain(ep)
            assert re.search(rf"-A {chain} .*-j DNAT --to-destination {re.escape(ep)}", rules), f"{chain} がない"
        else:
            chain = nft_service_chain()
            assert f"chain {chain}" in rules and f"{ip} . 8080" in rules, f"{chain} か {ep} がない"
    udp = [e for e in events if e["proto"] == 17]
    assert any(e["original"].endswith("-> 10.96.0.10:53") and e["reply"].startswith("10.244.0.10:53") for e in udp), \
        f"{mode}: DNS の DNAT がない"
    print(f"{mode}: {len(tcp)} 件のアクセスで、conntrack の届いた Pod とサーバーの答えが一致。ルールの名前も一致")


def check_trace():
    d = RES / "iptables"
    answers = [l.split(": ", 1)[1].strip() for l in (d / "trace-access.txt").read_text().splitlines()]
    hits = re.findall(r"nat:(KUBE-SEP-\w+):rule:\S+:ACCEPT .*--to-destination (\S+)", (d / "trace.txt").read_text())
    # SYN だけが nat の表を通る（続くパケットは conntrack が書き換える）ので、ヒットは接続ごとに1つ。
    assert len(hits) == len(answers), f"TRACE のヒット {len(hits)} 件、アクセス {len(answers)} 件"
    for (chain, ep), ans in zip(hits, answers):
        assert chain == sep_chain(ep), f"{chain} != {sep_chain(ep)}"
        assert POD_OF_IP[ep.split(":")[0]] == ans, f"TRACE は {ep}、サーバーの答えは {ans}"
    print(f"iptables TRACE: {len(hits)} 件で、当たった KUBE-SEP とサーバーの答えが一致")


if __name__ == "__main__":
    check_mode("iptables")
    check_mode("nftables")
    check_trace()
