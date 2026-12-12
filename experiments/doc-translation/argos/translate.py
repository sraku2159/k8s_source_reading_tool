"""Argos Translate（オフラインの翻訳モデル）で訳す単位を訳し、訳文と計測した値を書き出す。

使い方は ../README.md の「Argos Translate」を見る。

    python -I translate.py --model <translate-en_ja-*.argosmodel> --units ../results/units.json \
        --out ../results/argos-placeholder --mode placeholder

mode:
  raw          説明文をそのまま渡す。
  placeholder  原文のまま残す語（units.json の keep）を記号に置き換えてから訳し、訳したあとに戻す。
"""

import argparse
import json
import os
import re
import resource
import sys
import time


def placeholder(i):
    # 翻訳モデルが訳さずに写しやすい形を、試して選んだ（README を見る）。
    return f"X{i}X"


def protect(text, keep):
    """keep の語を記号へ置き換える。戻すための対応を返す。

    置き換えは1回の走査で行う。語ごとに順に置き換えると、数字の語（"0" など）が、
    先に入れた記号（X0X）の中の数字まで置き換えてしまうため。
    """
    toks = sorted(set(t for t in keep if t), key=len, reverse=True)
    if not toks:
        return text, {}
    pattern = re.compile("|".join(re.escape(t) for t in toks))
    index = {t: i for i, t in enumerate(toks)}
    mapping = {}

    def repl(m):
        ph = placeholder(index[m.group(0)])
        mapping[ph] = m.group(0)
        return ph

    return pattern.sub(repl, text), mapping


def restore(text, mapping):
    return re.sub(r"X\d+X", lambda m: mapping.get(m.group(0), m.group(0)), text)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--model", required=True)
    ap.add_argument("--units", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--mode", choices=["raw", "placeholder"], default="placeholder")
    args = ap.parse_args()

    t0 = time.monotonic()
    import argostranslate.package
    import argostranslate.translate

    argostranslate.package.install_from_path(args.model)
    langs = argostranslate.translate.get_installed_languages()
    en = next(l for l in langs if l.code == "en")
    ja = next(l for l in langs if l.code == "ja")
    tr = en.get_translation(ja)
    load_s = time.monotonic() - t0

    with open(args.units, encoding="utf-8") as f:
        units = json.load(f)

    items = []
    t1 = time.monotonic()
    for u in units:
        out_lines = []
        # 改行の数を保つため、行ごとに訳す。空の行は空のまま残す。
        for line in u["text"].split("\n"):
            if not line.strip():
                out_lines.append(line)
                continue
            if args.mode == "placeholder":
                src, mapping = protect(line, u.get("keep") or [])
                out_lines.append(restore(tr.translate(src), mapping))
            else:
                out_lines.append(tr.translate(line))
        items.append({"id": u["id"], "ja": "\n".join(out_lines)})
    translate_s = time.monotonic() - t1

    os.makedirs(args.out, exist_ok=True)
    with open(os.path.join(args.out, "translations.json"), "w", encoding="utf-8") as f:
        json.dump({"method": f"argos-translate en_ja {args.mode}", "items": items}, f, ensure_ascii=False, indent=2)
        f.write("\n")
    rss = resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
    if sys.platform != "darwin":
        rss *= 1024  # Linux はキロバイトで返す
    run = {
        "mode": args.mode,
        "units": len(units),
        "chars": sum(len(u["text"]) for u in units),
        "loadSeconds": round(load_s, 2),
        "translateSeconds": round(translate_s, 2),
        "maxRSSBytes": rss,
    }
    with open(os.path.join(args.out, "run.json"), "w", encoding="utf-8") as f:
        json.dump(run, f, indent=2)
        f.write("\n")
    print(json.dumps(run))


if __name__ == "__main__":
    main()
