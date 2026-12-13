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
// mode 4（deep）: 読んだ値の中のポインタを、型の表に沿って深さ maxdepth までたどる
#define WMAX 64            // 1件でたどる対象の数（作業の列の長さ）
#define HMAX 512           // 1つの対象で読むバイト数の上限
#define NP 16              // 1つの型で、たどるポインタの数の上限（超えた分はユーザー空間が dropped に数える）
#define NCNT 4             // スライスの要素をたどる数の上限
#define STRMAX 64          // 文字列の中身を読む上限
#define STR_TID 0xfffffffeu
#define K_PTR 1
#define K_STR 2
#define K_SLICE 3
#define K_IFACE 4
#define K_EFACE 5
#define PK(d, n) ((((__u32)(d)) << 16) | ((__u32)(n) & 0xffff))

struct cfg {
	__u32 mode;
	__u32 nfuncs;
	__u64 rbflags; // ring buffer に出すときの flags（BPF_RB_NO_WAKEUP なら読み手を起こさない）
	__u64 stack_hi_off; // runtime.g の stack.hi の位置（DWARF から）
	__u32 maxdepth;     // mode 4: たどる深さ
	__u32 nent;         // mode 4: 入口のフレームの、レジスタにある引数の数
	struct {
		__u8 kind, r0, r1, pad;
		__u32 tid;
	} ent[8];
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
	__u32 tid;  // mode 4: 値の型（ポインタを含まなければ NOTBL）
	__u32 pad2;
};

struct tptr {
	__u32 off;
	__u32 tid;
	__u8 kind;
	__u8 pad[3];
};

struct ttype {
	__u32 size;
	__u16 n;
	__u16 dropped; // NP を超えて表に入らなかったポインタの数
	struct tptr p[NP];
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
	__u32 nwork;     // mode 4: 作業の列に入れた数（= 読んだ対象の数）
	__u64 dur_ns;    // uprobe の中でかかった時間
	__u32 followed;  // たどったポインタ（列に入れた数のうち、深さ1以上）
	__u32 at_depth;  // 深さの上限で、たどらなかったポインタ
	__u32 cut_wfull; // 作業の列があふれて、たどれなかった
	__u32 cut_size;  // 対象が HMAX より大きく、読んだ範囲の外にあったポインタ
	__u32 cut_np;    // 型の表に入らなかったポインタ
	__u32 cut_type;  // インターフェースの中身の型が表にない
	__u32 cut_slice; // スライスの NCNT を超えた要素
	__u32 read_err;  // 読めなかった対象
	__u32 nilp;      // nil
	__u32 pad3;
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

struct went {
	__u64 addr;
	__u32 tid;
	__u16 depth;
	__u16 count; // 要素の数（文字列ならバイト数）
};

struct hval {
	__u64 addr;
	__u32 tid;
	__u16 depth;
	__s16 err;
	__u32 len;
	__u32 pad;
	__u8 data[HMAX + 16];
};

struct buf {
	struct hdr h;
	union {
		__u8 stack[COPYMAX];
		struct {
			struct val v[MAXV];
			struct hval hv[WMAX];
		};
	};
	struct went w[WMAX];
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

struct {
	__uint(type, BPF_MAP_TYPE_ARRAY);
	__uint(max_entries, 1); // ユーザー空間が型の数に直す
	__type(key, __u32);
	__type(value, struct ttype);
} types SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, 1); // ユーザー空間が数に直す
	__type(key, __u64);   // runtime の型の番地
	__type(value, __u32); // その型の値を読む型の番号（ポインタの型なら指す先）
} rtypes SEC(".maps");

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

// dc = 深さ << 16 | 要素の数（BPF の関数の引数は5つまで）
static __always_inline void push(struct buf *b, struct cfg *c, __u64 addr, __u32 tid, __u32 dc)
{
	__u32 depth = dc >> 16, count = dc & 0xffff;
	if (addr == 0) {
		b->h.nilp++;
		return;
	}
	if (depth > c->maxdepth) {
		b->h.at_depth++;
		return;
	}
	__u32 n = b->h.nwork;
	if (n >= WMAX) {
		b->h.cut_wfull++;
		return;
	}
	n &= WMAX - 1;
	b->w[n].addr = addr;
	b->w[n].tid = tid;
	b->w[n].depth = depth;
	b->w[n].count = count;
	b->h.nwork = n + 1;
	if (depth > 0)
		b->h.followed++;
}

static __always_inline void resolve(struct buf *b, struct cfg *c, __u64 rt, __u64 data, __u32 depth)
{
	if (rt == 0) {
		b->h.nilp++;
		return;
	}
	__u32 *t = bpf_map_lookup_elem(&rtypes, &rt);
	if (!t) {
		b->h.cut_type++;
		return;
	}
	push(b, c, data, *t, PK(depth, 1));
}

struct fctx {
	struct buf *b;
	struct cfg *c;
	struct ttype *t;
	struct hval *hv;
	__u32 np, d, sz;
};

// 読んだ対象の中の、ポインタ1つを見る（i = 要素の番号 * np + ポインタの番号）
static long field(__u32 i, struct fctx *f)
{
	struct buf *b = f->b;
	struct cfg *c = f->c;
	if (f->np == 0)
		return 1;
	__u32 k = i / f->np, p = i % f->np;
	if (p >= NP)
		return 1;
	struct tptr *tp = &f->t->p[p];
	__u32 off = k * f->t->size + tp->off;
	__u32 need = tp->kind == K_PTR ? 8 : 16;
	if (off + need > f->sz) {
		b->h.cut_size++;
		return 0;
	}
	off &= HMAX - 1;
	asm volatile("" : "+r"(off));
	__u64 w0 = *(__u64 *)&f->hv->data[off];
	__u64 w1 = *(__u64 *)&f->hv->data[off + 8];
	__u32 d = f->d;
	switch (tp->kind) {
	case K_PTR:
		push(b, c, w0, tp->tid, PK(d + 1, 1));
		break;
	case K_STR:
		if (w1 > 0)
			push(b, c, w0, STR_TID, PK(d + 1, w1 > STRMAX ? STRMAX : w1));
		break;
	case K_SLICE:
		if (w1 > NCNT)
			b->h.cut_slice += w1 - NCNT;
		if (w1 > 0)
			push(b, c, w0, tp->tid, PK(d + 1, w1 > NCNT ? NCNT : w1));
		break;
	case K_IFACE: {
		__u64 rt = 0;
		if (w0 != 0)
			bpf_probe_read_user(&rt, 8, (void *)(w0 + 8));
		resolve(b, c, rt, w1, d + 1);
		break;
	}
	case K_EFACE:
		resolve(b, c, w0, w1, d + 1);
		break;
	}
	return 0;
}

static long proc(__u32 i, struct ctx2 *x)
{
	struct buf *b = x->b;
	struct cfg *c = x->c;
	if (i >= b->h.nwork)
		return 1;
	__u32 wi = i & (WMAX - 1);
	struct went *w = &b->w[wi];
	struct hval *hv = &b->hv[wi];
	hv->addr = w->addr;
	hv->tid = w->tid;
	hv->depth = w->depth;
	hv->err = 0;
	hv->len = 0;
	__u32 d = w->depth;
	if (w->tid == STR_TID) {
		__u32 m = w->count;
		if (m > STRMAX)
			m = STRMAX;
		asm volatile("" : "+r"(m));
		if (bpf_probe_read_user(hv->data, m, (void *)w->addr) < 0) {
			hv->err = 1;
			b->h.read_err++;
		} else {
			hv->len = m;
		}
		return 0;
	}
	__u32 tid = w->tid;
	struct ttype *t = bpf_map_lookup_elem(&types, &tid);
	if (!t) {
		b->h.cut_type++;
		return 0;
	}
	__u32 cnt = w->count;
	if (cnt > NCNT)
		cnt = NCNT;
	__u64 total = (__u64)t->size * cnt;
	__u32 sz = total > HMAX ? HMAX : (__u32)total;
	asm volatile("" : "+r"(sz));
	if (sz > HMAX)
		sz = HMAX;
	if (bpf_probe_read_user(hv->data, sz, (void *)w->addr) < 0) {
		hv->err = 1;
		b->h.read_err++;
		return 0;
	}
	hv->len = sz;
	b->h.cut_np += (__u32)t->dropped * cnt;
	struct fctx f = {.b = b, .c = c, .t = t, .hv = hv, .np = t->n, .d = d, .sz = sz};
	if (f.np > 0)
		bpf_loop(cnt * f.np, field, &f, 0);
	return 0;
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
		if (x->c->mode == 4 && sl->tid != NOTBL)
			push(b, x->c, cfa + (__s64)sl->off, sl->tid, PK(0, 1));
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
	h->nwork = 0;
	h->followed = h->at_depth = h->cut_wfull = h->cut_size = h->cut_np = h->cut_type = h->cut_slice = 0;
	h->read_err = h->nilp = 0;
	h->dur_ns = 0;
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
	} else if (c->mode == 4) {
		struct ctx2 x = {.b = b, .c = c};
		// 入口のフレームの、レジスタにある引数（ポインタとインターフェース）
		for (int k = 0; k < 8; k++) {
			if (k >= c->nent)
				break;
			__u32 r0 = c->ent[k].r0 & 7, r1 = c->ent[k].r1 & 7;
			if (c->ent[k].kind == K_PTR)
				push(b, c, h->regs[r0], c->ent[k].tid, PK(1, 1));
			else if (c->ent[k].kind == K_IFACE || c->ent[k].kind == K_EFACE) {
				__u64 rt = h->regs[r0];
				if (c->ent[k].kind == K_IFACE && rt != 0) {
					__u64 itab = rt;
					rt = 0;
					bpf_probe_read_user(&rt, 8, (void *)(itab + 8));
				}
				resolve(b, c, rt, h->regs[r1], 1);
			}
		}
		bpf_loop(MAXF - 1, read_frame, &x, 0);
		bpf_loop(WMAX, proc, &x, 0);
		// v は MAXV の分をまるごと送り、その後ろに読んだ対象を続ける（試作なので詰めない）
		__u32 nw = h->nwork;
		if (nw > WMAX)
			nw = WMAX;
		sz += (__u64)MAXV * sizeof(struct val) + (__u64)nw * sizeof(struct hval);
	}
	h->dur_ns = bpf_ktime_get_ns() - h->ts;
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
