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
static long (*bpf_probe_read_kernel)(void *dst, __u32 size, const void *src) = (void *)113;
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
// scratch は PERCPU_ARRAY の値で、1つの値は 32KB まで（カーネルの PCPU_MIN_UNIT_SIZE）。48 なら約 29KB に収まる。
#define MAX_STRINGS 48
#define MAX_BYTES 512
#define MAX_DUP 4 // 同じ番地の観測の数
// OP_BYTES の size（expr.BytesToBoundary と expr.BoundaryBytes）
#define BYTES_TO_BOUNDARY 2
#define BOUNDARY_BYTES 4096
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
	__u32 nslots; // 読む手順が使う値の場所の数（expr.Program.NumSlots）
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

// data の文字列の部分の大きさ。すべての文字列を MAX_BYTES 写しても収まる。
#define STR_AREA (MAX_STRINGS * (sizeof(struct strhdr) + MAX_BYTES))
// 次の文字列を書き始めてよい位置の上限（そこから見出しと MAX_BYTES が収まる）。
#define STR_LAST (STR_AREA - sizeof(struct strhdr) - MAX_BYTES)

#define STACK_BYTES (NSTACK * 8)
#define SLOT_BYTES (MAX_SLOTS * 8)

// ring buffer に送る1件。data には使った分だけを、スタック（nstack バイト）、写せた文字列（used バイト）、値の場所
// （nslots 個）の順に詰めて並べ、その長さだけ送る。文字列は見出し（番号と長さ）と中身の順に 8 バイトの境目で並び、
// 読めなかった文字列は並べない。
struct record {
	__u64 ts;       // CLOCK_MONOTONIC のナノ秒
	__u64 pid_tgid; // ホストの名前空間の値
	__u64 ip;
	__u32 probe;
	__u32 nslots;   // data の終わりに並べた値の場所の数
	__u64 retaddr;  // flags の 1 のとき、呼び出し元への戻り番地（x86 は [sp]、arm64 は X30）
	__s64 nstack;   // bpf_get_stack が返したバイト数（負なら失敗で、data にスタックはない）
	__u64 used;     // data に書いた文字列のバイト数
	__u64 ok[MAX_SLOTS / 64];
	char data[STACK_BYTES + STR_AREA + SLOT_BYTES];
};

struct scratch {
	__u64 regs[32];
	__u64 slots[MAX_SLOTS]; // 読む手順の途中の値。番号で引くので、送るときに data へ写す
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
	__u64 stk; // data の先頭のスタックのバイト数（文字列はその後ろから）
};

static __attribute__((always_inline)) int ok(struct scratch *s, __u8 i)
{
	return (s->rec.ok[(i >> 6) & 3] >> (i & 63)) & 1;
}

static __attribute__((always_inline)) void set(struct scratch *s, __u8 i, __u64 v)
{
	s->slots[i] = v;
	s->rec.ok[(i >> 6) & 3] |= 1ULL << (i & 63);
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
			set(s, o->dst, s->regs[o->a & 31] + o->imm);
		break;
	case OP_CONST:
		set(s, o->dst, o->imm);
		break;
	case OP_LOAD: {
		__u64 sz = o->size;
		if (!ok(s, o->a) || sz == 0 || sz > 8)
			break;
		asm volatile("if %[sz] <= 8 goto +1; %[sz] = 8" : [sz] "+r"(sz));
		if (bpf_probe_read_user(&v, sz, (void *)(s->slots[o->a] + o->imm)) == 0)
			set(s, o->dst, v);
		break;
	}
	case OP_INDEX:
		if (ok(s, o->a) && ok(s, o->b) && ok(s, o->c) && s->slots[o->b] < s->slots[o->c])
			set(s, o->dst, s->slots[o->a] + s->slots[o->b] * o->imm);
		break;
	case OP_BYTES: {
		if (!ok(s, o->a))
			break;
		__u64 n;
		if (ok(s, o->b))
			n = s->slots[o->b];
		else if (o->size == BYTES_TO_BOUNDARY) // 長さが読めなければ、次の境目まで（expr.BytesToBoundary）
			n = BOUNDARY_BYTES - (s->slots[o->a] & (BOUNDARY_BYTES - 1));
		else
			break;
		if (n > MAX_BYTES) {
			if (o->size == 0) // size 1 と 2 は、超えたら MAX_BYTES で切る（値を記録するとき）
				break;
			n = MAX_BYTES;
		}
		asm volatile("if %[n] <= 512 goto +1; %[n] = 0" : [n] "+r"(n));
		__u64 stk = x->stk;
		asm volatile("if %[stk] <= %[max] goto +1; %[stk] = 0" : [stk] "+r"(stk) : [max] "i"(STACK_BYTES));
		__u64 off = r->used;
		if (off > STR_LAST)
			break;
		asm volatile("if %[off] <= %[last] goto +1; %[off] = 0" : [off] "+r"(off) : [last] "i"(STR_LAST));
		char *d = &r->data[stk + off];
		struct strhdr *h = (void *)d;
		if (bpf_probe_read_user(d + sizeof(*h), n, (void *)s->slots[o->a]) != 0)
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
	__u64 stk = 0;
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
		if (i == 0) { // 同じ番地の観測は同じスタックを使う
			long n = bpf_get_stack(ctx, r->data, STACK_BYTES, BPF_F_USER_STACK);
			r->nstack = n;
			stk = n > 0 ? (n & ~7ULL) : 0;
		}
		r->ok[0] = r->ok[1] = r->ok[2] = r->ok[3] = 0;
		r->used = 0;
		struct run x = {.p = p, .s = s, .stk = stk};
		bpf_loop(MAX_OPS, step, &x, 0);
		__u64 used = r->used;
		if (used > STR_AREA)
			used = STR_AREA;
		__u64 nslots = p->nslots;
		if (nslots > MAX_SLOTS)
			nslots = MAX_SLOTS;
		__u64 nbytes = nslots * 8;
		asm volatile("if %[nb] <= %[max] goto +1; %[nb] = 0" : [nb] "+r"(nbytes) : [max] "i"(SLOT_BYTES));
		__u64 off = stk + used;
		asm volatile("if %[off] <= %[max] goto +1; %[off] = 0" : [off] "+r"(off) : [max] "i"(STACK_BYTES + STR_AREA));
		// 使った値の場所だけを文字列の後ろへ写す（map の値の中の写しなので失敗しないが、失敗なら値の場所は送らない）。
		if (bpf_probe_read_kernel(&r->data[off], nbytes, s->slots) != 0)
			nbytes = 0;
		r->nslots = nbytes / 8;
		__u64 size = __builtin_offsetof(struct record, data) + off + nbytes;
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
