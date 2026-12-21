import { describe, expect, it } from "vitest";
import type { PositionState } from "./currentPosition";
import { advance, enqueue, initialPacedState, nextDue, paceNote, type PacedState, type PacingOptions } from "./pacing";

const options: PacingOptions = { dwellMs: 100, idleMs: 1000, maxWaiting: 3 };

/** トレース traceId で、previous から component に来た位置。 */
const at = (traceId: string, component: string, previous?: string, fn = ""): PositionState => ({
  traceId,
  current: { component, function: fn },
  previous,
  retired: [],
});

/** 強調を消した位置。 */
const cleared = (traceId: string): PositionState => ({ traceId, retired: [] });

/** 時刻 now に位置を順に並べる。 */
const feed = (steps: [PositionState, number][], from: PacedState = initialPacedState) =>
  steps.reduce((s, [next, now]) => enqueue(s, next, now, options), from);

describe("enqueue", () => {
  it("shows the first position at once", () => {
    const s = feed([[at("t1", "kube-apiserver"), 10]]);
    expect(s).toEqual({ shown: at("t1", "kube-apiserver"), shownAt: 10, waiting: [], skipped: 0 });
  });

  it("keeps a highlight for the dwell time and queues what comes meanwhile", () => {
    const s = feed([
      [at("t1", "kube-apiserver"), 0],
      [at("t1", "etcd", "kube-apiserver"), 10],
      [at("t1", "kube-controller-manager", "etcd"), 20],
    ]);
    expect(s.shown).toEqual(at("t1", "kube-apiserver"));
    expect(s.waiting).toEqual([at("t1", "etcd", "kube-apiserver"), at("t1", "kube-controller-manager", "etcd")]);
    expect(nextDue(s, options)).toBe(100);
  });

  it("shows a new position at once when the shown one has stayed long enough", () => {
    const s = feed([
      [at("t1", "kube-apiserver"), 0],
      [at("t1", "etcd", "kube-apiserver"), 150],
    ]);
    expect(s).toEqual({ shown: at("t1", "etcd", "kube-apiserver"), shownAt: 150, waiting: [], skipped: 0 });
  });

  it("replaces the shown position when only the function moved", () => {
    const s = feed([
      [at("t1", "etcd", "kube-apiserver", "a"), 0],
      [at("t1", "etcd", "kube-apiserver", "b"), 10],
    ]);
    expect(s).toEqual({ shown: at("t1", "etcd", "kube-apiserver", "b"), shownAt: 0, waiting: [], skipped: 0 });
  });

  it("merges back-and-forth between the same two components into one queued highlight", () => {
    const s = feed([
      [at("t1", "etcd", "kube-apiserver"), 0],
      [at("t1", "kube-apiserver", "etcd"), 10],
      [at("t1", "etcd", "kube-apiserver"), 20],
      [at("t1", "kube-apiserver", "etcd", "f"), 30],
    ]);
    expect(s.shown).toEqual(at("t1", "etcd", "kube-apiserver"));
    expect(s.waiting).toEqual([at("t1", "kube-apiserver", "etcd", "f")]);
  });

  it("keeps the order from the start and replaces the last queued position beyond the limit", () => {
    const s = feed([
      [at("t1", "a"), 0],
      [at("t1", "b", "a"), 1],
      [at("t1", "c", "b"), 2],
      [at("t1", "d", "c"), 3],
      [at("t1", "e", "d"), 4],
      [at("t1", "f", "e"), 5],
    ]);
    expect(s.waiting).toEqual([at("t1", "b", "a"), at("t1", "c", "b"), at("t1", "f", "e")]);
    expect(s.skipped).toBe(2);
  });

  it("switches to a new trace at once and drops what was queued for the old one", () => {
    const s = feed([
      [at("t1", "a"), 0],
      [at("t1", "b", "a"), 10],
      [at("t1", "c", "b"), 11],
      [at("t1", "d", "c"), 12],
      [at("t1", "e", "d"), 13],
      [at("t2", "kube-apiserver"), 20],
    ]);
    expect(s).toEqual({ shown: at("t2", "kube-apiserver"), shownAt: 20, waiting: [], skipped: 0 });
  });

  it("clears the highlight only after the shown one has stayed for the idle time", () => {
    const s = feed([
      [at("t1", "a"), 0],
      [cleared("t1"), 500],
    ]);
    expect(s.shown).toEqual(at("t1", "a"));
    expect(nextDue(s, options)).toBe(1000);
    expect(advance(s, 1000, options)).toEqual({ shown: cleared("t1"), shownAt: 1000, waiting: [], skipped: 0 });
  });
});

describe("advance", () => {
  const queued = feed([
    [at("t1", "a"), 0],
    [at("t1", "b", "a"), 10],
    [at("t1", "c", "b"), 20],
  ]);

  it("keeps the state before the shown position has stayed for the dwell time", () => {
    expect(advance(queued, 99, options)).toBe(queued);
  });

  it("shows the queued positions one at a time", () => {
    const first = advance(queued, 100, options);
    expect(first).toEqual({ shown: at("t1", "b", "a"), shownAt: 100, waiting: [at("t1", "c", "b")], skipped: 0 });
    expect(advance(first, 150, options)).toBe(first);
    expect(advance(first, 200, options)).toEqual({ shown: at("t1", "c", "b"), shownAt: 200, waiting: [], skipped: 0 });
  });

  it("has nothing to do when nothing is queued", () => {
    const shown = feed([[at("t1", "a"), 0]]);
    expect(nextDue(shown, options)).toBeUndefined();
    expect(advance(shown, 10_000, options)).toBe(shown);
  });
});

describe("paceNote", () => {
  it.each([
    { name: "says nothing when the highlight is not behind", pace: { waiting: 0, skipped: 0 }, want: undefined },
    {
      name: "says the highlight is behind and how many are left",
      pace: { waiting: 3, skipped: 0 },
      want: "強調は通った順に1つずつ進めるため、実際の処理より遅れています（あと 3 か所）。",
    },
    {
      name: "says how many were skipped",
      pace: { waiting: 0, skipped: 2 },
      want: "順番待ちの数が上限を超えたため、途中の 2 か所は強調せずに飛ばしました。",
    },
  ])("$name", ({ pace, want }) => {
    expect(paceNote(pace)).toBe(want);
  });
});
