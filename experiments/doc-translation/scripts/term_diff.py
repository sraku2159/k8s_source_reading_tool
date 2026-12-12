"""訳し直す前と後の訳文を、説明文ごとにカタカナと漢字の語の集合で比べる。

訳した説明文どうしで訳語が違う形のぶれ（「待ち受け」と「リッスン」）は、
用語集の確かめと mixedWords では見つけられない。訳し直すと、直したい語のほかの
訳もずれることがあるので、前と後で消えた語と増えた語を挙げて人が読む。

    python3 -I scripts/term_diff.py <前の translations.json> <後の translations.json> [<units.json>]

後の訳文にある id だけを比べる。units.json を渡すと英語の説明文も表示する。
1行に1件の JSON を出す（id、removed、added、ほかに en）。違いのない件は出さない。
"""

import json
import re
import sys

# カタカナの連なり（長音を含む）と、漢字の連なり。漢字のあとの送り仮名は語に含めない。
WORD = re.compile(r"[ァ-ヺー]{2,}|[一-鿿々]+")


def words(text):
    """訳文に出てくるカタカナと漢字の語の集合を返す。"""
    return set(WORD.findall(text))


def diff(before, after):
    """消えた語と増えた語を、それぞれ並べたリストで返す。"""
    b, a = words(before), words(after)
    return sorted(b - a), sorted(a - b)


def load(path):
    with open(path, encoding="utf-8") as fh:
        return {t["id"]: t["ja"] for t in json.load(fh)["items"]}


def main():
    before, after = load(sys.argv[1]), load(sys.argv[2])
    en = {}
    if len(sys.argv) > 3:
        with open(sys.argv[3], encoding="utf-8") as fh:
            en = {u["id"]: u["text"] for u in json.load(fh)}
    for id_, ja in after.items():
        if id_ not in before:
            continue
        removed, added = diff(before[id_], ja)
        if not removed and not added:
            continue
        row = {"id": id_, "removed": removed, "added": added}
        if id_ in en:
            row["en"] = en[id_]
        print(json.dumps(row, ensure_ascii=False))


if __name__ == "__main__":
    main()
