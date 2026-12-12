// 関数の入口で、止めずに、スタックのすべてのフレームを記録する uprobe（実験 #123 用）。
//
// フレームはフレームポインタでたどる。Go（amd64）のフレームでは、RBP が呼び出し元の RBP を積んだ場所を指し、
// その上（+8）が戻り番地、+16 がそのフレームの CFA（DWARF の DW_OP_call_frame_cfa）になる。
// 入口ではまだ自分のフレームを積んでいないので、自分の CFA は RSP+8、呼び出し元の番地は [RSP]。
//
// mode:
//   3 入口だけ（フレームをたどらない。uprobe そのものの負荷を見る比べ用）
//   0 フレームの番地と CFA だけ（関数名と位置だけにする方法）
//   1 スタックを丸ごと写す（RSP から goroutine のスタックの上端まで、COPYMAX まで）。値はユーザー空間が DWARF で読み解く
//   2 決まった場所だけ読む。ユーザー空間が関数ごとに、変数の CFA からの位置と大きさの表を作って map に入れる。
//     カーネルは各フレームの番地から関数を二分探索で引き、表の場所を読む。string は中身も SMAX まで読む
#include <linux/bpf.h>
#include <linux/ptrace.h>

#define SEC(n) __attribute__((section(n), used))
#define __uint(name, val) int (*name)[val]
#define __type(name, val) typeof(val) *name

static long (*bpf_ringbuf_output)(void *rb, void *data, __u64 size, __u64 flags) = (void *)130;
static long (*bpf_probe_read_user)(void *dst, __u32 size, const void *src) = (void *)112;
static __u64 (*bpf_ktime_get_ns)(void) = (void *)5;
static void *(*bpf_map_lookup_elem)(void *map, const void *key) = (void *)1;
static __u32 (*bpf_get_smp_processor_id)(void) = (void *)8;
static long (*bpf_loop)(__u32 nr_loops, void *callback_fn, void *callback_ctx, __u64 flags) = (void *)181;

#define MAXF 64
#define NV 32
#define MAXV 512
#define VMAX 32
#define SMAX 32
#define COPYMAX (64 * 1024)
#define NOTBL 0xffffffffu

struct cfg {
	__u32 mode;
	__u32 nfuncs;
	__u64 rbflags; // ring buffer に出すときの flags（BPF_RB_NO_WAKEUP なら読み手を起こさない）
	__u64 stack_hi_off; // runtime.g の stack.hi の位置（DWARF から）
};

struct fn {
	__u64 start;
	__u32 tbl;
	__u32 pad;
};

struct slot {
	__s32 off;  // CFA からの位置
	__u16 size; // 読む大きさ（VMAX まで）
	__u8 kind;  // 0 そのまま、1 string（ヘッダを読み、中身も読む）
	__u8 pad;
};

struct tbl {
	__u32 n;
	__u32 pad;
	struct slot s[NV];
};

struct hdr {
	__u64 ts;
	__u64 g;
	__u64 regs[9]; // AX, BX, CX, DI, SI, R8, R9, R10, R11（入口のフレームの引数）
	__u64 rsp;
	__u64 stack_hi;
	__u32 mode;
	__u32 nframes;
	__u32 truncated; // MAXF で打ち切ったら 1
	__u32 nvals;
	__u32 copied;    // mode 1 で写したバイト数
	__u32 pad;
	__u64 pc[MAXF];
	__u64 cfa[MAXF];
};

struct val {
	__u16 frame;
	__u16 slot;
	__s16 err; // 0 読めた、1 読めなかった、2 string の中身が読めなかった
	__u16 slen;
	__u8 data[VMAX];
	__u8 str[SMAX];
};

struct buf {
	struct hdr h;
	union {
		__u8 stack[COPYMAX];
		struct val v[MAXV];
	};
};

struct {
	__uint(type, BPF_MAP_TYPE_ARRAY);
	__uint(max_entries, 1);
	__type(key, __u32);
	__type(value, struct cfg);
} cfgmap SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_ARRAY);
	__uint(max_entries, 1); // ユーザー空間が関数の数に直す
	__type(key, __u32);
	__type(value, struct fn);
} funcs SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_ARRAY);
	__uint(max_entries, 1); // ユーザー空間が表の数に直す
	__type(key, __u32);
	__type(value, struct tbl);
} tables SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_ARRAY);
	__uint(max_entries, 1); // ユーザー空間が CPU の数に直す
	__type(key, __u32);
	__type(value, struct buf);
} bufs SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_RINGBUF);
	__uint(max_entries, 1 << 26);
} events SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_ARRAY);
	__uint(max_entries, 1);
	__type(key, __u32);
	__type(value, __u64);
} lost SEC(".maps"); // ring buffer に入らなかったイベントの数

struct ctx2 {
	struct buf *b;
	struct cfg *c;
};

// 番地 pc を含む関数を二分探索で引く（funcs は start の昇順）
static __always_inline __u32 find_tbl(__u64 pc, __u32 n)
{
	__u32 lo = 0, hi = n;
	for (int i = 0; i < 20; i++) {
		if (lo + 1 >= hi)
			break;
		__u32 mid = (lo + hi) / 2;
		struct fn *f = bpf_map_lookup_elem(&funcs, &mid);
		if (!f)
			return NOTBL;
		if (f->start <= pc)
			lo = mid;
		else
			hi = mid;
	}
	struct fn *f = bpf_map_lookup_elem(&funcs, &lo);
	if (!f || f->start > pc)
		return NOTBL;
	return f->tbl;
}

static long read_frame(__u32 i, struct ctx2 *x)
{
	struct buf *b = x->b;
	// フレーム0（入口）は変数がレジスタにあるので、ユーザー空間が regs から読む
	__u32 fi = i + 1;
	if (fi >= b->h.nframes)
		return 1;
	fi &= MAXF - 1;
	asm volatile("" : "+r"(fi)); // 検証器が範囲を見失わないように、clang に式を組み替えさせない
	__u64 pc = b->h.pc[fi];
	__u64 cfa = b->h.cfa[fi];
	// 戻り番地は呼び出しの次の命令なので、1つ前で引く
	__u32 ti = find_tbl(pc - 1, x->c->nfuncs);
	if (ti == NOTBL)
		return 0;
	struct tbl *t = bpf_map_lookup_elem(&tables, &ti);
	if (!t)
		return 0;
	for (int s = 0; s < NV; s++) {
		if (s >= t->n)
			break;
		__u32 n = b->h.nvals;
		if (n >= MAXV)
			return 1;
		n &= MAXV - 1;
		asm volatile("" : "+r"(n));
		struct val *v = &b->v[n];
		struct slot *sl = &t->s[s];
		v->frame = fi;
		v->slot = s;
		v->err = 0;
		v->slen = 0;
		__u32 sz = sl->size;
		if (sz > VMAX)
			sz = VMAX;
		if (bpf_probe_read_user(v->data, sz, (void *)(cfa + (__s64)sl->off)) < 0) {
			v->err = 1;
		} else if (sl->kind == 1) {
			__u64 p = *(__u64 *)&v->data[0];
			__u64 l = *(__u64 *)&v->data[8];
			__u32 m = l > SMAX ? SMAX : l;
			if (m > 0 && bpf_probe_read_user(v->str, m, (void *)p) < 0)
				v->err = 2;
			v->slen = m;
		}
		b->h.nvals = n + 1;
	}
	return 0;
}

SEC("uprobe") int on_enter(struct pt_regs *ctx)
{
	__u32 zero = 0;
	struct cfg *c = bpf_map_lookup_elem(&cfgmap, &zero);
	__u32 cpu = bpf_get_smp_processor_id();
	struct buf *b = bpf_map_lookup_elem(&bufs, &cpu);
	if (!c || !b)
		return 0;
	struct hdr *h = &b->h;
	h->ts = bpf_ktime_get_ns();
	h->g = ctx->r14;
	h->regs[0] = ctx->rax;
	h->regs[1] = ctx->rbx;
	h->regs[2] = ctx->rcx;
	h->regs[3] = ctx->rdi;
	h->regs[4] = ctx->rsi;
	h->regs[5] = ctx->r8;
	h->regs[6] = ctx->r9;
	h->regs[7] = ctx->r10;
	h->regs[8] = ctx->r11;
	h->rsp = ctx->rsp;
	h->mode = c->mode;
	h->nvals = 0;
	h->copied = 0;
	h->truncated = 0;
	h->stack_hi = 0;
	bpf_probe_read_user(&h->stack_hi, 8, (void *)(ctx->r14 + c->stack_hi_off));

	if (c->mode == 3) {
		h->nframes = 0;
		bpf_ringbuf_output(&events, b, 64, c->rbflags);
		return 0;
	}
	// フレームをたどる
	h->pc[0] = ctx->rip;
	h->cfa[0] = ctx->rsp + 8;
	__u64 pc = 0, fp = ctx->rbp;
	bpf_probe_read_user(&pc, 8, (void *)ctx->rsp);
	__u32 n = 1;
	for (int i = 1; i < MAXF; i++) {
		if (pc == 0 || fp == 0 || fp <= ctx->rsp || (h->stack_hi && fp >= h->stack_hi))
			break;
		h->pc[i] = pc;
		h->cfa[i] = fp + 16;
		n = i + 1;
		__u64 nfp = 0;
		pc = 0;
		if (bpf_probe_read_user(&pc, 8, (void *)(fp + 8)) < 0)
			break;
		if (bpf_probe_read_user(&nfp, 8, (void *)fp) < 0)
			break;
		if (nfp <= fp) {
			// いちばん外のフレーム（runtime.goexit など）は、番地だけ残す。CFA は分からないので 0
			if (pc != 0 && i + 1 < MAXF) {
				h->pc[i + 1] = pc;
				h->cfa[i + 1] = 0;
				n = i + 2;
			}
			break;
		}
		fp = nfp;
		if (i == MAXF - 1 && pc != 0)
			h->truncated = 1;
	}
	h->nframes = n;

	__u64 sz = sizeof(struct hdr);
	if (c->mode == 1) {
		__u64 len = COPYMAX;
		if (h->stack_hi > ctx->rsp && h->stack_hi - ctx->rsp < COPYMAX)
			len = h->stack_hi - ctx->rsp;
		if (len > COPYMAX)
			len = COPYMAX;
		if (bpf_probe_read_user(b->stack, len, (void *)ctx->rsp) == 0)
			h->copied = len;
		sz += h->copied;
	} else if (c->mode == 2) {
		struct ctx2 x = {.b = b, .c = c};
		bpf_loop(MAXF - 1, read_frame, &x, 0);
		__u32 nv = h->nvals;
		if (nv > MAXV)
			nv = MAXV;
		sz += (__u64)nv * sizeof(struct val);
	}
	if (sz > sizeof(struct buf))
		sz = sizeof(struct buf);
	if (bpf_ringbuf_output(&events, b, sz, c->rbflags) < 0) {
		__u64 *l = bpf_map_lookup_elem(&lost, &zero);
		if (l)
			__sync_fetch_and_add(l, 1);
	}
	return 0;
}

char LICENSE[] SEC("license") = "GPL";
