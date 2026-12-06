import unittest

import term_diff


class TermDiffTest(unittest.TestCase):
    def test_finds_listen_change(self):
        # results/claude-sonnet と results/claude-sonnet-glossary44 の 8845c1237244 の最初の文
        before = "外部 JWT 署名者が待ち受けているソケットへのパスです。"
        after = "外部 JWT 署名者がリッスンしているソケットへのパスです。"
        removed, added = term_diff.diff(before, after)
        self.assertEqual(removed, ["受", "待"])
        self.assertEqual(added, ["リッスン"])

    def test_kanji_words_and_unchanged_words(self):
        self.assertEqual(term_diff.diff("Pod の数です。", "Pod の個数です。"), (["数"], ["個数"]))
        self.assertEqual(term_diff.diff("署名者です。", "署名者になります。"), ([], []))

    def test_ignores_latin_and_single_katakana(self):
        self.assertEqual(term_diff.words("Master の ノ です"), set())


if __name__ == "__main__":
    unittest.main()
