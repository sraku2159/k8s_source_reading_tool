package gopls

import "testing"

func TestColumnConversion(t *testing.T) {
	text := "package x\n\nvar 挨拶, s = \"𝄞\", f()\r\n"
	cases := []struct {
		line, column, utf16 int
	}{
		{1, 1, 0},
		{1, 9, 8},
		{3, 5, 4},   // 挨
		{3, 11, 6},  // ,
		{3, 17, 12}, // 𝄞 の前の "
		{3, 22, 15}, // 𝄞（UTF-16 で2つ）のあとの "
		{3, 28, 21}, // 行の終わり（\r は含めない）
	}
	for _, c := range cases {
		got, err := byteColumnToUTF16(text, c.line, c.column)
		if err != nil || got != c.utf16 {
			t.Errorf("byteColumnToUTF16(%d:%d) = %d, %v; want %d", c.line, c.column, got, err, c.utf16)
		}
		back, err := utf16ToByteColumn(text, c.line, c.utf16)
		if err != nil || back != c.column {
			t.Errorf("utf16ToByteColumn(%d:%d) = %d, %v; want %d", c.line, c.utf16, back, err, c.column)
		}
	}
	for _, c := range [][2]int{{0, 1}, {4, 2}, {9, 1}, {3, 29}, {3, 0}} {
		if _, err := byteColumnToUTF16(text, c[0], c[1]); err == nil {
			t.Errorf("byteColumnToUTF16(%d:%d) succeeded, want an error", c[0], c[1])
		}
	}
	if _, err := utf16ToByteColumn(text, 3, 22); err == nil {
		t.Error("utf16ToByteColumn past the end of the line succeeded")
	}
}

func TestURI(t *testing.T) {
	p := "/tmp/a b/c#d.go"
	got, err := uriPath(fileURI(p))
	if err != nil || got != p {
		t.Errorf("uriPath(fileURI(%q)) = %q, %v", p, got, err)
	}
	if _, err := uriPath("https://example.com/x.go"); err == nil {
		t.Error("uriPath accepted a non-file URI")
	}
	if rel, ok := relInside("/r", "/r/a/b.go"); !ok || rel != "a/b.go" {
		t.Errorf("relInside = %q, %v", rel, ok)
	}
	for _, p := range []string{"/r", "/other/x.go", "/r2/x.go", "/r/../x.go"} {
		if _, ok := relInside("/r", p); ok {
			t.Errorf("relInside(/r, %q) = inside", p)
		}
	}
}
