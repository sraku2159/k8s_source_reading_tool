"""組ごとの差（追跡あり − なし）を、ツールが出す形（domain.Overhead.GapSummary）で読む。

  python3 -I gaps.py results/summary.txt > results/gaps.txt

summary.txt の表（analyze.py の出力）から、watch と audit それぞれの組ごとの差について、中央値、25%・75% 点
（線形に補う）、中央値が 95% 以上の確率で入る幅（並べた順位から決める。15組なら小さい方から4番目と大きい方から
4番目）を出す。GapSummary と同じ計算。
"""
import sys
from math import comb


def quantile(xs, p):
    h = (len(xs) - 1) * p
    lo = int(h)
    if lo >= len(xs) - 1:
        return xs[-1]
    return xs[lo] + (h - lo) * (xs[lo + 1] - xs[lo])


def median_range_rank(n):
    k, cdf = 0, 0.0
    for i in range(n):
        cdf += comb(n, i) / 2**n
        if 2 * cdf > 0.05:
            break
        k = i + 1
    return k


def main():
    pairs = {}
    for line in open(sys.argv[1]):
        f = line.rstrip("\n").split("\t")
        if len(f) != 5 or f[0] == "pair":
            continue
        untraced = f[1].startswith("untraced-") or "-u-" in f[1]
        pairs.setdefault(f[0], {})["u" if untraced else "t"] = (float(f[2]), float(f[3]))
    for label, col in (("watch", 0), ("audit", 1)):
        gaps = sorted(v["t"][col] - v["u"][col] for v in pairs.values() if "u" in v and "t" in v)
        k = median_range_rank(len(gaps))
        rng = f"{gaps[k - 1]:.1f}..{gaps[-k]:.1f}" if k else "なし（6組未満）"
        print(f"{label}: n={len(gaps)} median={quantile(gaps, 0.5):.1f} q1={quantile(gaps, 0.25):.1f} "
              f"q3={quantile(gaps, 0.75):.1f} median95={rng} (k={k})")


main()
