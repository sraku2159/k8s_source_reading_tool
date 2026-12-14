// 関数の入口で、引数のレジスタの値（9つ）がどの空間を指すかをカーネルの中で決める（実験 #555）。
//
// 決め方（上から順に、当てはまったところで決める）:
//   1. 0 なら nil
//   2. いまの goroutine のスタックの範囲 [g.stack.lo, g.stack.hi) に入ればスタック。g は R14（amd64 の ABIInternal）
//   3. ELF のセクションの範囲（ユーザー空間が cfg に入れる）に入れば、そのセクションの分類
//   4. Go のヒープのアリーナで span を引く（runtime の spanOfHeap と同じ手順）。
//      mheap_.arenas[0][arenaIndex(p)] → heapArena.spans[(p/pageSize)%pagesPerArena] → mspan の state と範囲。
//      state が mSpanInUse ならヒープ、mSpanManual ならほかの goroutine のスタックなどランタイムが手で管理するメモリ
//   5. どれでもなければ、そのほか
//
// 変異（mutate.sh が -D で入れる）: MUT_NO_GSTACK（2 を飛ばす）、MUT_BASE0（arenaBaseOffset を引かない）、
// MUT_NO_STATE（span の state を見ずにヒープとする）、MUT_G_R15（g を R15 から読む）。

#include <linux/bpf.h>
#include <linux/ptrace.h>

#define SEC(n) __attribute__((section(n), used))
#define __uint(name, val) int (*name)[val]
#define __type(name, val) typeof(val) *name

static void *(*bpf_map_lookup_elem)(void *map, const void *key) = (void *)1;
static __u64 (*bpf_ktime_get_ns)(void) = (void *)5;
static __u64 (*bpf_get_current_pid_tgid)(void) = (void *)14;
static long (*bpf_probe_read_user)(void *dst, __u32 size, const void *src) = (void *)112;
static long (*bpf_ringbuf_output)(void *rb, void *data, __u64 size, __u64 flags) = (void *)130;

#define NARGS 9
#define NSEC 8

enum {
	C_OTHER = 0, C_NIL, C_STACK, C_HEAP, C_MANUAL, C_DATA, C_BSS, C_RODATA, C_TEXT, C_ARENA_FREE, C_READ_ERR
};

#define MODE_ENTRY 0 // レジスタを写すだけ（比べるため）
#define MODE_STACK 1 // 1〜3 まで（g のスタックとセクション。ヒープのアリーナは引かない）
#define MODE_FULL 2  // 1〜5

struct sec {
	__u64 lo, hi;
	__u64 cls;
};

struct cfg {
	__u32 mode;
	__u32 nsec;
	__u64 g_stack_off;    // runtime.g の stack の位置（lo はその +0、hi は +8）
	__u64 arenas_addr;    // &mheap_.arenas[0]（L1 は1つだけの linux/amd64 の前提）
	__u64 arena_base;     // arenaBaseOffset
	__u64 arena_shift;    // log2(heapArenaBytes)
	__u64 l2_entries;     // 1 << arenaL2Bits
	__u64 page_shift;     // log2(pageSize)
	__u64 pages_per_arena;
	__u64 spans_off;      // runtime.heapArena の spans の位置
	__u64 start_off;      // runtime.mspan の startAddr の位置
	__u64 npages_off;     // runtime.mspan の npages の位置
	__u64 state_off;      // runtime.mspan の state の位置（mSpanStateBox の中の1バイト）
	struct sec sec[NSEC];
};

struct event {
	__u64 ts;
	__u64 dur_ns; // 判定にかかった時間（bpf_ktime_get_ns の差）
	__u64 pid_tgid;
	__u64 g, lo, hi;
	__u64 regs[NARGS];
	__u8 cls[NARGS];
	__u8 pad[7];
};

struct {
	__uint(type, BPF_MAP_TYPE_ARRAY);
	__uint(max_entries, 1);
	__type(key, __u32);
	__type(value, struct cfg);
} cfgs SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_PERCPU_ARRAY);
	__uint(max_entries, 1);
	__type(key, __u32);
	__type(value, struct event);
} scratch SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_RINGBUF);
	__uint(max_entries, 1 << 22);
} events SEC(".maps");

#define BPF_RB_NO_WAKEUP 1

static __attribute__((always_inline)) __u8 classify(struct cfg *c, __u64 v, __u64 lo, __u64 hi, __u64 l2)
{
	if (v == 0)
		return C_NIL;
#ifndef MUT_NO_GSTACK
	if (v >= lo && v < hi)
		return C_STACK;
#endif
#pragma unroll
	for (int i = 0; i < NSEC; i++) {
		if (i < c->nsec && v >= c->sec[i].lo && v < c->sec[i].hi)
			return (__u8)c->sec[i].cls;
	}
	if (c->mode != MODE_FULL)
		return C_OTHER;
#ifdef MUT_BASE0
	__u64 idx = v >> c->arena_shift;
#else
	__u64 idx = (v - c->arena_base) >> c->arena_shift;
#endif
	if (idx >= c->l2_entries || l2 == 0)
		return C_OTHER;
	__u64 ha = 0;
	// L2 の表は大きな予約で、アリーナを取ったことのない番地のページには一度も触れていない。触れていないページは
	// bpf_probe_read_user では読めない（ページフォルトを起こせない）ので、読めなければアリーナはないとする。
	if (bpf_probe_read_user(&ha, 8, (void *)(l2 + idx * 8)) < 0)
		return C_OTHER;
	if (ha == 0)
		return C_OTHER; // アリーナが一度も取られていない番地
	__u64 page = (v >> c->page_shift) & (c->pages_per_arena - 1);
	__u64 s = 0;
	if (bpf_probe_read_user(&s, 8, (void *)(ha + c->spans_off + page * 8)) < 0)
		return C_READ_ERR;
	if (s == 0)
		return C_ARENA_FREE;
	__u64 start = 0, npages = 0;
	__u8 state = 0;
	if (bpf_probe_read_user(&start, 8, (void *)(s + c->start_off)) < 0 ||
	    bpf_probe_read_user(&npages, 8, (void *)(s + c->npages_off)) < 0 ||
	    bpf_probe_read_user(&state, 1, (void *)(s + c->state_off)) < 0)
		return C_READ_ERR;
	// 空いた span の中ほどのページには古い span が残ることがあるので、範囲も見る（spanOfHeap と同じ）
	if (v < start || v >= start + (npages << c->page_shift))
		return C_ARENA_FREE;
#ifdef MUT_NO_STATE
	return C_HEAP;
#else
	if (state == 1)
		return C_HEAP;
	if (state == 2)
		return C_MANUAL;
	return C_ARENA_FREE;
#endif
}

SEC("uprobe")
int on_enter(struct pt_regs *ctx)
{
	__u32 k = 0;
	struct cfg *c = bpf_map_lookup_elem(&cfgs, &k);
	struct event *e = bpf_map_lookup_elem(&scratch, &k);
	if (!c || !e)
		return 0;
	__u64 t0 = bpf_ktime_get_ns();
	e->ts = t0;
	e->pid_tgid = bpf_get_current_pid_tgid();
	// ABIInternal の整数の引数のレジスタの順
	e->regs[0] = ctx->rax; e->regs[1] = ctx->rbx; e->regs[2] = ctx->rcx; e->regs[3] = ctx->rdi; e->regs[4] = ctx->rsi;
	e->regs[5] = ctx->r8; e->regs[6] = ctx->r9; e->regs[7] = ctx->r10; e->regs[8] = ctx->r11;
#ifdef MUT_G_R15
	e->g = ctx->r15;
#else
	e->g = ctx->r14;
#endif
	e->lo = 0;
	e->hi = 0;
	__u64 l2 = 0;
	if (c->mode != MODE_ENTRY) {
		__u64 st[2] = {0, 0};
		if (bpf_probe_read_user(st, 16, (void *)(e->g + c->g_stack_off)) == 0) {
			e->lo = st[0];
			e->hi = st[1];
		}
		if (c->mode == MODE_FULL)
			bpf_probe_read_user(&l2, 8, (void *)c->arenas_addr);
#pragma unroll
		for (int i = 0; i < NARGS; i++)
			e->cls[i] = classify(c, e->regs[i], e->lo, e->hi, l2);
	}
	e->dur_ns = bpf_ktime_get_ns() - t0;
	bpf_ringbuf_output(&events, e, sizeof(*e), BPF_RB_NO_WAKEUP);
	return 0;
}

char LICENSE[] SEC("license") = "GPL";
