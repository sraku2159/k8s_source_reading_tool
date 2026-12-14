// natwatch: netfilter のフックに BPF のプログラムを置き（BPF_PROG_TYPE_NETFILTER、カーネル 6.4 以降）、
// 新しい接続の最初のパケットで、conntrack の元の向き（送り元 -> Service の ClusterIP:port）と
// 返事の向き（Pod の IP:port -> 送り元）を送る。DNAT（優先度 -100）のあとの優先度で置くので、
// 返事の向きには kube-proxy のルールが選んだ Pod が入っている。実験 #530 用。
// kprobe と fentry を使わない（開発用の VM では両方とも許されていない）。
// vmlinux.h を使わず、CO-RE で使うフィールドだけを定義する。
#include <linux/types.h>
#include <linux/bpf.h>
#include <bpf/bpf_helpers.h>
#include <bpf/bpf_core_read.h>
#include <bpf/bpf_tracing.h>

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

struct event {
	__u64 ts_ns;
	__u32 hook;      // 0: PREROUTING、3: LOCAL_OUT
	__u32 reserved;
	__u32 orig_src, orig_dst, reply_src, reply_dst; // IPv4 だけ（ネットワークのバイト順）
	__u16 orig_sport, orig_dport, reply_sport, reply_dport;
	__u8 proto;
	__u8 pad[3];
	__s32 ret;
};

struct {
	__uint(type, BPF_MAP_TYPE_RINGBUF);
	__uint(max_entries, 1 << 20);
} events SEC(".maps");

SEC("netfilter")
int on_hook(struct bpf_nf_ctx *ctx)
{
	unsigned long nfct = ctx->skb->_nfct;
	if ((nfct & 7UL) != 2 /* IP_CT_NEW */ || nfct < 8)
		return 1; /* NF_ACCEPT */
	struct nf_conn *ct = (struct nf_conn *)(nfct & ~7UL);
	if (BPF_CORE_READ(ct, tuplehash[0].tuple.src.l3num) != 2 /* AF_INET */)
		return 1;
	__u32 odst = BPF_CORE_READ(ct, tuplehash[0].tuple.dst.u3.ip);
	__u32 rsrc = BPF_CORE_READ(ct, tuplehash[1].tuple.src.u3.ip);
	__u16 odport = BPF_CORE_READ(ct, tuplehash[0].tuple.dst.u.all);
	__u16 rsport = BPF_CORE_READ(ct, tuplehash[1].tuple.src.u.all);
	if (odst == rsrc && odport == rsport)
		return 1; /* 宛先の書き換えなし */
	struct event *e = bpf_ringbuf_reserve(&events, sizeof(*e), 0);
	if (!e)
		return 1;
	e->ts_ns = bpf_ktime_get_ns();
	e->hook = BPF_CORE_READ(ctx->state, hook);
	e->reserved = 0;
	e->orig_src = BPF_CORE_READ(ct, tuplehash[0].tuple.src.u3.ip);
	e->orig_dst = odst;
	e->reply_src = rsrc;
	e->reply_dst = BPF_CORE_READ(ct, tuplehash[1].tuple.dst.u3.ip);
	e->orig_sport = BPF_CORE_READ(ct, tuplehash[0].tuple.src.u.all);
	e->orig_dport = odport;
	e->reply_sport = rsport;
	e->reply_dport = BPF_CORE_READ(ct, tuplehash[1].tuple.dst.u.all);
	e->proto = BPF_CORE_READ(ct, tuplehash[0].tuple.dst.protonum);
	e->ret = 0;
	bpf_ringbuf_submit(e, 0);
	return 1;
}
