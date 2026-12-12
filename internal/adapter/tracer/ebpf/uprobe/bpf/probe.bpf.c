// 観測する番地に付ける uprobe のプログラム。観測の式を翻訳した読む手順（expr.Op の並び）を、観測した瞬間に
// 実行して、結果を ring buffer に送る。読む手順の意味は Go の expr.Run と同じ（そちらが参照の実装）。
//
// 観測は実行時の番地（ip）と、同じ番地での番号（idx）で引く。BPF の cookie を使わないので、perf の uprobe の
// PMU でも tracefs の uprobe_events でも同じプログラムを付けられる。
//
// システムのヘッダに頼らない（clang -target bpf だけでビルドできる）。ビルドの手順は ../generate.go。

typedef unsigned char __u8;
typedef unsigned short __u16;
typedef unsigned int __u32;
typedef int __s32;
typedef unsigned long long __u64;
typedef long long __s64;

#define SEC(n) __attribute__((section(n), used))
#define __uint(name, val) int (*name)[val]
#define __type(name, val) typeof(val) *name

// linux/bpf.h の値
#define BPF_MAP_TYPE_HASH 1
#define BPF_MAP_TYPE_ARRAY 2
#define BPF_MAP_TYPE_PERCPU_ARRAY 6
#define BPF_MAP_TYPE_RINGBUF 27
#define BPF_F_USER_STACK (1ULL << 8)

static void *(*bpf_map_lookup_elem)(void *map, const void *key) = (void *)1;
static __u64 (*bpf_ktime_get_ns)(void) = (void *)5;
static __u64 (*bpf_get_current_pid_tgid)(void) = (void *)14;
static long (*bpf_get_stack)(void *ctx, void *buf, __u32 size, __u64 flags) = (void *)67;
static long (*bpf_probe_read_user)(void *dst, __u32 size, const void *src) = (void *)112;
#define BPF_RB_NO_WAKEUP 1
static long (*bpf_ringbuf_output)(void *rb, void *data, __u64 size, __u64 flags) = (void *)130;
static long (*bpf_loop)(__u32 nr_loops, void *callback_fn, void *callback_ctx, __u64 flags) = (void *)181;

// 観測した瞬間のレジスタを、DWARF のレジスタの番号の順に regs へ写す。
#if defined(__TARGET_ARCH_x86)
struct pt_regs {
	__u64 r15, r14, r13, r12, bp, bx, r11, r10, r9, r8, ax, cx, dx, si, di, orig_ax, ip, cs, flags, sp, ss;
};
#define NREGS 17
static __attribute__((always_inline)) void copy_regs(struct pt_regs *c, __u64 *r)
{
	r[0] = c->ax; r[1] = c->dx; r[2] = c->cx; r[3] = c->bx; r[4] = c->si; r[5] = c->di; r[6] = c->bp; r[7] = c->sp;
	r[8] = c->r8; r[9] = c->r9; r[10] = c->r10; r[11] = c->r11; r[12] = c->r12; r[13] = c->r13; r[14] = c->r14;
	r[15] = c->r15; r[16] = c->ip;
}
#define REG_IP(c) ((c)->ip)
#define REG_SP(c) ((c)->sp)
// 関数の入口と RET の直前では、呼び出し元への戻り番地はスタックの先頭にある。
#define READ_RA(c, dst) bpf_probe_read_user((dst), 8, (void *)REG_SP(c))
#elif defined(__TARGET_ARCH_arm64)
struct pt_regs {
	__u64 regs[31], sp, pc, pstate;
};
#define NREGS 32
static __attribute__((always_inline)) void copy_regs(struct pt_regs *c, __u64 *r)
{
#pragma unroll
	for (int i = 0; i < 31; i++)
		r[i] = c->regs[i];
	r[31] = c->sp;
}
#define REG_IP(c) ((c)->pc)
#define REG_SP(c) ((c)->sp)
// 関数の入口と RET の直前では、呼び出し元への戻り番地はリンクレジスタ（X30）にある。
#define READ_RA(c, dst) (*(dst) = (c)->regs[30])
#else
#error "build with -D__TARGET_ARCH_x86 or -D__TARGET_ARCH_arm64"
#endif

// expr の上限と同じ値（expr.MaxOps、MaxSlots、MaxStrings、MaxBytes）。
#define MAX_OPS 256
#define MAX_SLOTS 256
// scratch は PERCPU_ARRAY の値で、1つの値は 32KB まで（カーネルの PCPU_MIN_UNIT_SIZE）。48 なら約 27KB に収まる。
#define MAX_STRINGS 48
#define MAX_BYTES 512
#define MAX_DUP 4 // 同じ番地の観測の数
#define NSTACK 64

enum { OP_REG = 1, OP_ADDR, OP_CONST, OP_LOAD, OP_INDEX, OP_BYTES };

struct op {
	__u8 code, dst, a, b, c, size;
	__u16 pad;
	__s64 imm;
};

// 観測1つぶんの設定。flags の 1 は、[sp] を呼び出し元への戻り番地として読む（関数の入口と RET）。
struct prog {
	__u32 probe; // ユーザー空間が付けた観測の番号
	__u32 flags;
	__u32 nops;
	__u32 nstrings;
	struct op ops[MAX_OPS];
};

struct key {
	__u64 ip;
	__u32 idx;
	__u32 pad;
};

// 写した文字列1つの見出し。後ろに len バイトの中身が続き、次の見出しは 8 バイトの境目から始まる。
struct strhdr {
	__u16 idx; // 文字列の番号（op の dst）
	__u16 pad;
	__s32 len;
};

// strs の大きさ。すべての文字列を MAX_BYTES 写しても収まる。
#define STR_AREA (MAX_STRINGS * (sizeof(struct strhdr) + MAX_BYTES))
// 次の文字列を書き始めてよい位置の上限（そこから見出しと MAX_BYTES が収まる）。
#define STR_LAST (STR_AREA - sizeof(struct strhdr) - MAX_BYTES)

// ring buffer に送る1件。strs は写せた文字列だけを詰めて並べ、使った used バイトだけ送る（読めなかった文字列は
// 並べない）。
struct record {
	__u64 ts;       // CLOCK_MONOTONIC のナノ秒
	__u64 pid_tgid; // ホストの名前空間の値
	__u64 ip;
	__u32 probe;
	__u32 pad;
	__u64 retaddr;  // flags の 1 のとき、呼び出し元への戻り番地（x86 は [sp]、arm64 は X30）
	__s64 nstack;   // bpf_get_stack が返したバイト数（負なら失敗）
	__u64 stack[NSTACK];
	__u64 slots[MAX_SLOTS];
	__u64 ok[MAX_SLOTS / 64];
	__u64 used; // strs に書いたバイト数
	char strs[STR_AREA];
};

struct scratch {
	__u64 regs[32];
	struct record rec;
};

struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, 4096);
	__type(key, struct key);
	__type(value, struct prog);
} progs SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_PERCPU_ARRAY);
	__uint(max_entries, 1);
	__type(key, __u32);
	__type(value, struct scratch);
} scratch SEC(".maps");

// ring buffer があふれて送れなかった件数（Event.Lost）。
struct {
	__uint(type, BPF_MAP_TYPE_ARRAY);
	__uint(max_entries, 1);
	__type(key, __u32);
	__type(value, __u64);
} lost SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_RINGBUF);
	__uint(max_entries, 1 << 24);
} events SEC(".maps");

struct run {
	struct prog *p;
	struct scratch *s;
};

static __attribute__((always_inline)) int ok(struct record *r, __u8 i)
{
	return (r->ok[(i >> 6) & 3] >> (i & 63)) & 1;
}

static __attribute__((always_inline)) void set(struct record *r, __u8 i, __u64 v)
{
	r->slots[i] = v;
	r->ok[(i >> 6) & 3] |= 1ULL << (i & 63);
}

static long step(__u32 i, struct run *x)
{
	struct prog *p = x->p;
	struct scratch *s = x->s;
	struct record *r = &s->rec;
	if (i >= p->nops)
		return 1;
		// clang は範囲の確かめを別のレジスタの写しにかけることがあり、検証器はそれでは範囲を知らない。
	// 使うレジスタそのものを asm で絞る（下の大きさも同じ）。
	__u64 j = i;
	asm volatile("%[j] &= 255" : [j] "+r"(j));
	struct op *o = &p->ops[j];
	__u64 v = 0;
	switch (o->code) {
	case OP_REG:
	case OP_ADDR:
		if (o->a < NREGS)
			set(r, o->dst, s->regs[o->a & 31] + o->imm);
		break;
	case OP_CONST:
		set(r, o->dst, o->imm);
		break;
	case OP_LOAD: {
		__u64 sz = o->size;
		if (!ok(r, o->a) || sz == 0 || sz > 8)
			break;
		asm volatile("if %[sz] <= 8 goto +1; %[sz] = 8" : [sz] "+r"(sz));
		if (bpf_probe_read_user(&v, sz, (void *)(r->slots[o->a] + o->imm)) == 0)
			set(r, o->dst, v);
		break;
	}
	case OP_INDEX:
		if (ok(r, o->a) && ok(r, o->b) && ok(r, o->c) && r->slots[o->b] < r->slots[o->c])
			set(r, o->dst, r->slots[o->a] + r->slots[o->b] * o->imm);
		break;
	case OP_BYTES: {
		if (!ok(r, o->a) || !ok(r, o->b))
			break;
		__u64 n = r->slots[o->b];
		if (n > MAX_BYTES) {
			if (o->size != 1) // size 1 は、超えたら MAX_BYTES で切る（値を記録するとき）
				break;
			n = MAX_BYTES;
		}
		asm volatile("if %[n] <= 512 goto +1; %[n] = 0" : [n] "+r"(n));
		__u64 off = r->used;
		if (off > STR_LAST)
			break;
		asm volatile("if %[off] <= %[last] goto +1; %[off] = 0" : [off] "+r"(off) : [last] "i"(STR_LAST));
		struct strhdr *h = (void *)&r->strs[off];
		if (bpf_probe_read_user(&r->strs[off + sizeof(*h)], n, (void *)r->slots[o->a]) != 0)
			break;
		h->idx = o->dst;
		h->len = n;
		r->used = off + sizeof(*h) + ((n + 7) & ~7ULL);
		break;
	}
	}
	return 0;
}

SEC("uprobe") int probe(struct pt_regs *ctx)
{
	__u32 zero = 0;
	struct scratch *s = bpf_map_lookup_elem(&scratch, &zero);
	if (!s)
		return 0;
	struct record *r = &s->rec;
	struct key k = {.ip = REG_IP(ctx)};
	copy_regs(ctx, s->regs);
	__u64 ts = bpf_ktime_get_ns();
	__u64 pid_tgid = bpf_get_current_pid_tgid();
	r->nstack = -1;
#pragma unroll
	for (int i = 0; i < MAX_DUP; i++) {
		k.idx = i;
		struct prog *p = bpf_map_lookup_elem(&progs, &k);
		if (!p)
			break;
		r->ts = ts;
		r->pid_tgid = pid_tgid;
		r->ip = k.ip;
		r->probe = p->probe;
		r->retaddr = 0;
		if (p->flags & 1)
			READ_RA(ctx, &r->retaddr);
		if (i == 0) // 同じ番地の観測は同じスタックを使う
			r->nstack = bpf_get_stack(ctx, r->stack, sizeof(r->stack), BPF_F_USER_STACK);
		r->ok[0] = r->ok[1] = r->ok[2] = r->ok[3] = 0;
		r->used = 0;
		struct run x = {.p = p, .s = s};
		bpf_loop(MAX_OPS, step, &x, 0);
		__u64 used = r->used;
		if (used > STR_AREA)
			used = STR_AREA;
		__u64 size = __builtin_offsetof(struct record, strs) + used;
		// 読み手を起こさない。読み手は決まった間隔で見に行く（起こすと1回あたり約 9 マイクロ秒増える。実験 0012）。
		if (bpf_ringbuf_output(&events, r, size, BPF_RB_NO_WAKEUP) < 0) {
			__u64 *l = bpf_map_lookup_elem(&lost, &zero);
			if (l)
				__sync_fetch_and_add(l, 1);
		}
	}
	return 0;
}

char LICENSE[] SEC("license") = "GPL";
