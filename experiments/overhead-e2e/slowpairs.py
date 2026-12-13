"""交互に流した測定の結果（-interleave）と、ホストの様子（-samples）を組ごとに並べる。

各組の始まりから4秒（追跡なしの回が流れるあいだ）のホストの CPU ティック（busy、steal、iowait）、load の最大値、
コンポーネントごとの CPU ティックの増え方を出す。追跡なしの回が延びた組で、延びなかった組と何が違ったかを見るため。

    python3 -I slowpairs.py results/run30-ebpf-interleave.txt results/run30-ebpf-interleave-samples.jsonl
"""
import datetime as dt
import json
import re
import sys


def parse_time(s):
    m = re.match(r"(.*\.\d{6})\d*(Z|[+-].*)$", s)
    if m:
        s = m.group(1) + m.group(2)
    return dt.datetime.fromisoformat(s.replace("Z", "+00:00"))


def read_log(path):
    pairs, runs = {}, {}
    for line in open(path, encoding="utf-8"):
        m = re.search(r"pair (\d+): (\S+)\.\.(\S+)", line)
        if m:
            pairs[int(m.group(1))] = parse_time(m.group(2))
        m = re.match(r"^(\d+)\t(\S+)ms\t(\S+)ms", line)
        if m:
            runs[int(m.group(1))] = (float(m.group(2)), float(m.group(3)))
    return pairs, runs


def window(samples, begin, seconds=4):
    end = begin + dt.timedelta(seconds=seconds)
    w = [s for s in samples if begin <= s["t"] <= end]
    if len(w) < 2:
        return None
    first, last = w[0], w[-1]
    row = {k: last["cpu"][k] - first["cpu"][k] for k in ("Busy", "Steal", "IOWait")}
    row["load1"] = max(s["load1"] for s in w)
    for i, p in enumerate(first["process"]):
        row[p["component"]] = last["process"][i]["ticks"] - p["ticks"]
    return row


def main(log_path, samples_path):
    pairs, runs = read_log(log_path)
    samples = [json.loads(l) for l in open(samples_path, encoding="utf-8")]
    for s in samples:
        s["t"] = parse_time(s["time"])
    for i in sorted(pairs):
        without, with_ = runs.get(i, (None, None))
        print(i, without, with_, json.dumps(window(samples, pairs[i]), ensure_ascii=False))


if __name__ == "__main__":
    main(sys.argv[1], sys.argv[2])
