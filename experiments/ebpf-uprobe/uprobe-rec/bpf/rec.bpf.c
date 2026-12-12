// 関数の入口と RET の位置で、止めずに記録する uprobe。
// Go の ABIInternal（amd64）: 整数とポインタの引数は AX, BX, CX, DI, SI, R8, R9, R10, R11 の順。戻り値も AX, BX, ...。
// R14 は今の goroutine（g）。
// 入口では、設定（cfg）に従って、引数のレジスタからポインタをたどって構造体のフィールドを写す。
// フィールドの位置（オフセット）は、ユーザー空間の側が対象のバイナリの DWARF から解いて cfg に入れる。
#include <linux/bpf.h>
#include <linux/ptrace.h>

#define SEC(n) __attribute__((section(n), used))
#define __uint(name, val) int (*name)[val]
#define __type(name, val) typeof(val) *name

static long (*bpf_ringbuf_output)(void *rb, void *data, __u64 size, __u64 flags) = (void *)130;
static long (*bpf_probe_read_user)(void *dst, __u32 size, const void *src) = (void *)112;
static __u64 (*bpf_ktime_get_ns)(void) = (void *)5;
static void *(*bpf_map_lookup_elem)(void *map, const void *key) = (void *)1;
static long (*bpf_get_stack)(void *ctx, void *buf, __u32 size, __u64 flags) = (void *)67;
#define BPF_F_USER_STACK_ (1ULL << 8)
#define NSTACK 64

#define NF 6
#define NSTEP 4
#define SMAX 40
#define KEYMAX 64

struct fspec {
	__u32 reg;  // 0 AX, 1 BX, 2 CX, 3 DI, 4 SI, 5 R8, 6 R9, 7 R10, 8 R11
	__u32 n;    // たどる段の数（1〜NSTEP）。最後の段以外は、足したあとの番地からポインタを読む
	__u32 kind; // 0 string、1 整数
	__u32 size; // 整数の大きさ（1, 2, 4, 8）
	__u64 off[NSTEP];
};

struct cfg {
	__u32 keystr; // 1 なら DI, SI を string として読む（syncDeployment の key）
	__u32 stack;  // 1 なら呼び出しのスタックを取る（フレームポインタをたどる）
	__u32 pad0;
	__u32 nf;
	struct fspec f[NF];
};

struct {
	__uint(type, BPF_MAP_TYPE_ARRAY);
	__uint(max_entries, 1);
	__type(key, __u32);
	__type(value, struct cfg);
} cfgmap SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_RINGBUF);
	__uint(max_entries, 1 << 22);
} events SEC(".maps");

struct fval {
	__u64 v;   // 整数の値、または string の長さ
	__s32 err; // 読めなかった段（-1 なら読めた）
	__u32 pad;
	char s[SMAX];
};

struct event {
	__u64 ts;
	__u64 g;
	__u64 ax;   // 入口: 受け手。RET: 戻り値の1つ目の語（error なら itab、0 なら nil）
	__u32 kind; // 0 入口、1 RET
	__u32 len;
	char key[KEYMAX];
	struct fval f[NF];
	__u64 retaddr; // 入口では [RSP] が呼び出し元への戻り番地（フレームポインタをたどる方法では抜ける）
	__s64 nstack;  // bpf_get_stack が返したバイト数（負なら失敗）
	__u64 stack[NSTACK];
};

// 大きいので、スタックでなく per-CPU の配列に置く
struct {
	__uint(type, BPF_MAP_TYPE_PERCPU_ARRAY);
	__uint(max_entries, 1);
	__type(key, __u32);
	__type(value, struct event);
} scratch SEC(".maps");

SEC("uprobe") int on_enter(struct pt_regs *ctx)
{
	__u32 zero = 0;
	struct cfg *c = bpf_map_lookup_elem(&cfgmap, &zero);
	struct event *e = bpf_map_lookup_elem(&scratch, &zero);
	if (!c || !e)
		return 0;
	__builtin_memset(e, 0, sizeof(*e));
	e->ts = bpf_ktime_get_ns();
	e->g = ctx->r14;
	e->ax = ctx->rax;
	e->kind = 0;
	// ctx のフィールドを変数の番号で読むと検証器が通さないので、先に配列へ写す
	__u64 regs[9] = {ctx->rax, ctx->rbx, ctx->rcx, ctx->rdi, ctx->rsi, ctx->r8, ctx->r9, ctx->r10, ctx->r11};
	if (c->keystr) {
		__u32 n = ctx->rsi > KEYMAX ? KEYMAX : ctx->rsi;
		e->len = n;
		if (n > 0 && n <= KEYMAX)
			bpf_probe_read_user(e->key, n, (void *)ctx->rdi);
	}
#pragma unroll
	for (int i = 0; i < NF; i++) {
		if (i >= c->nf)
			break;
		struct fspec *fs = &c->f[i];
		struct fval *fv = &e->f[i];
		fv->err = -1;
		__u32 r = fs->reg;
		if (r > 8)
			continue;
		__u64 addr = regs[r];
#pragma unroll
		for (int j = 0; j < NSTEP; j++) {
			if (j >= fs->n)
				break;
			addr += fs->off[j];
			if (j < fs->n - 1) {
				if (bpf_probe_read_user(&addr, 8, (void *)addr) < 0) {
					fv->err = j;
					break;
				}
			}
		}
		if (fv->err >= 0)
			continue;
		if (fs->kind == 0) {
			__u64 hdr[2];
			if (bpf_probe_read_user(hdr, 16, (void *)addr) < 0) {
				fv->err = fs->n;
				continue;
			}
			fv->v = hdr[1];
			__u32 n = hdr[1] > SMAX ? SMAX : hdr[1];
			if (n > 0 && n <= SMAX)
				bpf_probe_read_user(fv->s, n, (void *)hdr[0]);
		} else {
			__u64 v = 0;
			__u32 sz = fs->size;
			if (sz > 8) sz = 8;
			if (sz == 0) sz = 8;
			if (bpf_probe_read_user(&v, sz, (void *)addr) < 0)
				fv->err = fs->n;
			fv->v = v;
		}
	}
	if (c->stack) {
		bpf_probe_read_user(&e->retaddr, 8, (void *)ctx->rsp);
		e->nstack = bpf_get_stack(ctx, e->stack, sizeof(e->stack), BPF_F_USER_STACK_);
	}
	bpf_ringbuf_output(&events, e, sizeof(*e), 0);
	return 0;
}

SEC("uprobe") int on_ret(struct pt_regs *ctx)
{
	__u32 zero = 0;
	struct event *e = bpf_map_lookup_elem(&scratch, &zero);
	if (!e)
		return 0;
	e->ts = bpf_ktime_get_ns();
	e->g = ctx->r14;
	e->ax = ctx->rax;
	e->kind = 1;
	e->len = 0;
	// RET では入口のフィールドを送らない（大きさを揃えるため、中身は 0 にしない。読む側は kind で見分ける）
	bpf_ringbuf_output(&events, e, 32, 0);
	return 0;
}

char LICENSE[] SEC("license") = "GPL";
