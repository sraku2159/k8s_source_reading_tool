// netfilter のフックに置く BPF のプログラム（BPF_PROG_TYPE_NETFILTER、カーネル 6.4 以降）。宛先が書き換わった
// 新しい接続の最初のパケットで、conntrack の元の向き（送り元 -> 元の宛先）と返事の向き（書き換えた先 -> 送り元）を
// ring buffer に送る（docs/decisions/0030-service-access-events.md、実験 0025 の natwatch）。DNAT（優先度 -100）の
// あとの優先度で置くので、返事の向きには kube-proxy のルールが選んだ Pod が入っている。
//
// カーネルの側でやるのは、組を送ることと、送れなかった数を数えることだけ。プロトコルとフックの名前への直し方、
// 時刻の直し方はユーザー空間でやる。kprobe と fentry は使わない（開発用の VM では両方とも許されていない）。
// vmlinux.h を使わず、CO-RE で使うフィールドだけを定義する。
#include <linux/types.h>
#include <linux/bpf.h>
#include <bpf/bpf_helpers.h>
#include <bpf/bpf_core_read.h>

char LICENSE[] SEC("license") = "GPL";

union nf_inet_addr {
	__u32 all[4];
	__be32 ip;
} __attribute__((preserve_access_index));

union nf_conntrack_man_proto {
	__be16 all;
} __attribute__((preserve_access_index));

struct nf_conntrack_man {
	union nf_inet_addr u3;
	union nf_conntrack_man_proto u;
	__u16 l3num;
} __attribute__((preserve_access_index));

struct nf_conntrack_tuple {
	struct nf_conntrack_man src;
	struct {
		union nf_inet_addr u3;
		union {
			__be16 all;
		} u;
		__u8 protonum;
	} dst;
} __attribute__((preserve_access_index));

struct nf_conntrack_tuple_hash {
	struct nf_conntrack_tuple tuple;
} __attribute__((preserve_access_index));

struct nf_conn {
	unsigned long status;
	struct nf_conntrack_tuple_hash tuplehash[2];
} __attribute__((preserve_access_index));

struct sk_buff {
	unsigned long _nfct;
} __attribute__((preserve_access_index));

struct nf_hook_state {
	__u8 hook;
	__u8 pf;
} __attribute__((preserve_access_index));

struct bpf_nf_ctx {
	const struct nf_hook_state *state;
	struct sk_buff *skb;
};

// IPS_CONFIRMED_BIT（include/uapi/linux/netfilter/nf_conntrack_common.h）。
#define IPS_CONFIRMED (1UL << 3)

// record は internal/adapter/netobserver/ebpf の rawRecord と同じ並び（40 バイト）。
struct record {
	__u64 ts_ns;     // bpf_ktime_get_ns（CLOCK_MONOTONIC）
	__u32 hook;      // NF_INET_PRE_ROUTING（0）か NF_INET_LOCAL_OUT（3）
	__u32 proto;     // IP のプロトコルの番号
	__u32 orig_src, orig_dst, reply_src, reply_dst; // IPv4 だけ（ネットワークのバイト順）
	__u16 orig_sport, orig_dport, reply_sport, reply_dport; // ネットワークのバイト順
};
_Static_assert(sizeof(struct record) == 40, "keep recordSize in record.go in step");

struct {
	__uint(type, BPF_MAP_TYPE_RINGBUF);
	__uint(max_entries, 1 << 20);
} events SEC(".maps");

// ring buffer があふれて送れなかった数。
struct {
	__uint(type, BPF_MAP_TYPE_ARRAY);
	__uint(max_entries, 1);
	__type(key, __u32);
	__type(value, __u64);
} lost SEC(".maps");

SEC("netfilter")
int on_hook(struct bpf_nf_ctx *ctx)
{
	unsigned long nfct = ctx->skb->_nfct;
	if ((nfct & 7UL) != 2 /* IP_CT_NEW */ || nfct < 8)
		return 1; /* NF_ACCEPT */
	struct nf_conn *ct = (struct nf_conn *)(nfct & ~7UL);
	// 確定した接続は、最初のパケットがもう通ったもの（loopback で戻ったパケットや、SYN の送り直し）。
	if (BPF_CORE_READ(ct, status) & IPS_CONFIRMED)
		return 1;
	if (BPF_CORE_READ(ct, tuplehash[0].tuple.src.l3num) != 2 /* AF_INET */)
		return 1;
	__u32 odst = BPF_CORE_READ(ct, tuplehash[0].tuple.dst.u3.ip);
	__u32 rsrc = BPF_CORE_READ(ct, tuplehash[1].tuple.src.u3.ip);
	__u16 odport = BPF_CORE_READ(ct, tuplehash[0].tuple.dst.u.all);
	__u16 rsport = BPF_CORE_READ(ct, tuplehash[1].tuple.src.u.all);
	if (odst == rsrc && odport == rsport)
		return 1; /* 宛先の書き換えなし */
	struct record *r = bpf_ringbuf_reserve(&events, sizeof(*r), 0);
	if (!r) {
		__u32 zero = 0;
		__u64 *l = bpf_map_lookup_elem(&lost, &zero);
		if (l)
			__sync_fetch_and_add(l, 1);
		return 1;
	}
	r->ts_ns = bpf_ktime_get_ns();
	r->hook = BPF_CORE_READ(ctx->state, hook);
	r->proto = BPF_CORE_READ(ct, tuplehash[0].tuple.dst.protonum);
	r->orig_src = BPF_CORE_READ(ct, tuplehash[0].tuple.src.u3.ip);
	r->orig_dst = odst;
	r->reply_src = rsrc;
	r->reply_dst = BPF_CORE_READ(ct, tuplehash[1].tuple.dst.u3.ip);
	r->orig_sport = BPF_CORE_READ(ct, tuplehash[0].tuple.src.u.all);
	r->orig_dport = odport;
	r->reply_sport = rsport;
	r->reply_dport = BPF_CORE_READ(ct, tuplehash[1].tuple.dst.u.all);
	bpf_ringbuf_submit(r, 0);
	return 1;
}
