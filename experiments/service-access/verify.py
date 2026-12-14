"""results/ のデータから、実験 #530 の結論を確かめ直す。

確かめること（モードごと）:
1. natwatch（カーネルの conntrack）が示した届いた Pod が、Pod の代わりのサーバー自身の答え（access.txt）と一致する。
   正しさの根拠は、サーバーが返した名前（natwatch の入力とは別の観測）。
2. 当たったルールを rules.txt から決める。
   iptables: 届いた Pod の endpoint から KUBE-SEP-<sha256(サービスのポートの名前 + プロトコル + endpoint) の
     base32 の先頭16字> を作ると、その chain に endpoint への DNAT がある。endpoint まで一意に決まる。
   nftables: ClusterIP:port から services の map で行き先の chain を読み、その chain の numgen の map に
     届いた Pod の endpoint がある。決まるのは Service の chain までで、map のどの要素かは決まらない。
     chain の名前が service-<sha256("ns/名前/プロトコル/ポート名") の base32 の先頭8字>-... の計算と合うことも見る
     （名前の計算の確かめで、アクセスごとの根拠ではない）。
3. iptables の TRACE（netfilter 自身の観測）で当たった KUBE-SEP のルールが、そのときサーバーが返した名前と一致する。

使い方: python3 -I verify.py [--mutate | --mutate-name]
--mutate は Pod の IP と名前の対応を入れ替え、確かめが落ちることを見る。
--mutate-name はルールの名前の計算の入力（プロトコル）を変え、確かめが落ちることを見る。
"""
import base64, hashlib, json, pathlib, re, sys

HERE = pathlib.Path(__file__).resolve().parent
RES = HERE / "results"
POD_OF_IP = {"10.244.0.11": "pod-a", "10.244.0.12": "pod-b"}
if "--mutate" in sys.argv:
    POD_OF_IP = {"10.244.0.11": "pod-b", "10.244.0.12": "pod-a"}
PROTO = "udp" if "--mutate-name" in sys.argv else "tcp"


def b32(s, n):
    return base64.b32encode(hashlib.sha256(s.encode()).digest()).decode()[:n]


def sep_chain(endpoint):  # pkg/proxy/iptables/proxier.go servicePortEndpointChainName
    return "KUBE-SEP-" + b32("default/web:http" + PROTO + endpoint, 16)


def nft_service_chain():  # pkg/proxy/nftables/proxier.go servicePortChainNameBase
    name = f"default/web/{PROTO}/http"
    return "service-" + b32(name, 8) + "-" + name


def nft_chain_body(rules, name):
    m = re.search(rf"\tchain {re.escape(name)} {{\n(.*?)\n\t}}", rules, re.S)
    assert m, f"chain {name} がない"
    return m.group(1)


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
            routed = re.search(r"10\.96\.0\.100 \. tcp \. 80 : goto (\S+?),?\n", rules)
            assert routed, "services の map に 10.96.0.100:80 がない"
            chain = routed.group(1)
            assert chain == nft_service_chain(), f"名前の計算 {nft_service_chain()} と map の行き先 {chain} が違う"
            body = nft_chain_body(rules, chain)
            elems = re.findall(r"\d+ : (\d+\.\d+\.\d+\.\d+) \. (\d+)", body)
            assert (ip, ep.split(":")[1]) in elems, f"{chain} の map に {ep} がない: {elems}"
    udp = [e for e in events if e["proto"] == 17]
    assert any(e["original"].endswith("-> 10.96.0.10:53") and e["reply"].startswith("10.244.0.10:53") for e in udp), \
        f"{mode}: DNS の DNAT がない"
    what = "当たった KUBE-SEP のルールも決まった" if mode == "iptables" else "当たった Service の chain の map にその Pod がある（どの要素かは決まらない）"
    print(f"{mode}: {len(tcp)} 件のアクセスで、conntrack の届いた Pod とサーバーの答えが一致。{what}")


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
