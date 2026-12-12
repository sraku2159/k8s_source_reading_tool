"""claude -p の呼び出しごとの記録（results/claude-*/batches/*.json）から、モデル、思考のトークン数、ターン数を集計する。

    python3 -I scripts/sum_batches.py results/claude-haiku
"""

import glob
import json
import os
import sys


def main():
    for d in sys.argv[1:]:
        out = think = 0
        models = set()
        turns = []
        for f in sorted(glob.glob(os.path.join(d, "batches", "*.json"))):
            with open(f, encoding="utf-8") as fh:
                rec = json.load(fh)
            r = rec["result"]
            u = r.get("usage") or {}
            out += u.get("output_tokens", 0)
            think += (u.get("output_tokens_details") or {}).get("thinking_tokens", 0)
            models |= set((r.get("modelUsage") or {}).keys())
            turns.append(r.get("num_turns"))
        print(json.dumps({"dir": d, "outputTokens": out, "thinkingTokens": think, "models": sorted(models), "turns": turns}))


if __name__ == "__main__":
    main()
