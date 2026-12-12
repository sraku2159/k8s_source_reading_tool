"""用語集の語ごとに、訳文でどう訳されたかを数える。用語のぶれ（同じ英語の語を説明文によって違う形にしたもの）を見る。

原文（原文のまま残す語を除く）に英語の語がある説明文について、訳文を次のどれかに分ける。
  decided: 決めた訳語がある
  variant: 決めた訳語がなく、使わない訳語がある
  english: どちらもなく、英語の語が単独の語として残っている
  other:   どれでもない（別の訳語に訳した）

    python3 -I scripts/term_usage.py results/claude-sonnet/translations.json [英語の語の正規表現 ...]
"""

import json
import re
import sys

HERE = __file__.rsplit("/scripts/", 1)[0]


def load_glossary():
    out = []
    with open(HERE + "/glossary/glossary.tsv", encoding="utf-8") as fh:
        for line in fh:
            line = line.rstrip("\n")
            if not line or line.startswith("#"):
                continue
            pat, ja, var = line.split("\t")
            out.append((pat, [x for x in ja.split("|") if x], [x for x in var.split("|") if x]))
    return out


def strip_keep(s, keep):
    for k in sorted(keep or [], key=len, reverse=True):
        s = s.replace(k, " ")
    return s


def has_variant(dst, v):
    x, _, y = v.partition("!")
    if not y:
        return x in dst
    return dst.count(x) > dst.count(x + y)


def main():
    units = json.load(open(HERE + "/results/units.json", encoding="utf-8"))
    ja = {t["id"]: t["ja"] for t in json.load(open(sys.argv[1], encoding="utf-8"))["items"]}
    only = set(sys.argv[2:])
    for pat, decided, variants in load_glossary():
        if only and pat not in only:
            continue
        en = re.compile(pat.replace("(?i)", ""), re.I)
        counts = {"decided": [], "variant": [], "english": [], "other": []}
        for u in units:
            if u["id"] not in ja:
                continue
            src = strip_keep(u["text"], u["keep"])
            if not en.search(src):
                continue
            dst = strip_keep(ja[u["id"]], u["keep"])
            if any(d in dst for d in decided):
                k = "decided"
            elif any(has_variant(dst, v) for v in variants):
                k = "variant"
            elif re.search(r"(?<![A-Za-z0-9_\-/.])" + pat.replace("(?i)", "").replace("\\b", "") + r"(?![A-Za-z0-9_\-/])", dst, re.I):
                k = "english"
            else:
                k = "other"
            counts[k].append(u["id"])
        print(json.dumps({"term": pat, **{k: len(v) for k, v in counts.items()}, "ids": {k: v for k, v in counts.items() if v and k != "decided"}}, ensure_ascii=False))


if __name__ == "__main__":
    main()
