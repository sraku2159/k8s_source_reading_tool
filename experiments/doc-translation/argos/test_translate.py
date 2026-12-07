import unittest

from translate import protect, restore


class ProtectTest(unittest.TestCase):
    def test_numbers_do_not_break_placeholders(self):
        # "0" が、先に入れた記号 X0X の中の 0 を置き換えないこと。
        src, mapping = protect("Serve HTTPS. It cannot be switched off with 0.", ["HTTPS", "0"])
        self.assertEqual(src, "Serve X0X. It cannot be switched off with X1X.")
        self.assertEqual(restore("X0X を提供します。X1X で無効にできません。", mapping), "HTTPS を提供します。0 で無効にできません。")

    def test_longest_first(self):
        src, mapping = protect("Use --foo-bar and --foo.", ["--foo", "--foo-bar"])
        self.assertEqual(src, "Use X0X and X1X.")
        self.assertEqual(restore(src, mapping), "Use --foo-bar and --foo.")

    def test_unknown_placeholder_is_left(self):
        self.assertEqual(restore("X9X", {}), "X9X")


if __name__ == "__main__":
    unittest.main()
