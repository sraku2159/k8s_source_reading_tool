"""全件の訳文に、一部を訳し直した訳文を差し替えて書き出す。

    python3 -I scripts/merge_translations.py <全件の translations.json> <訳し直した translations.json> <出力>
"""

import json
import sys


def main():
    base_path, part_path, out_path = sys.argv[1:4]
    with open(base_path, encoding="utf-8") as fh:
        base = json.load(fh)
    with open(part_path, encoding="utf-8") as fh:
        part = json.load(fh)
    new = {t["id"]: t["ja"] for t in part["items"]}
    known = {t["id"] for t in base["items"]}
    missing = sorted(set(new) - known)
    if missing:
        sys.exit("ids not in base: %s" % missing)
    items = [{"id": t["id"], "ja": new.get(t["id"], t["ja"])} for t in base["items"]]
    out = {"method": "%s, %d items replaced by %s" % (base["method"], len(new), part["method"]), "items": items}
    with open(out_path, "w", encoding="utf-8") as fh:
        json.dump(out, fh, ensure_ascii=False, indent=2)
        fh.write("\n")
    print("replaced", len(new), "of", len(items))


if __name__ == "__main__":
    main()
