package process

import "testing"

func TestProcState(t *testing.T) {
	for _, tt := range []struct {
		stat string
		want byte
	}{
		{"12 (kube-apiserver) t 1 12 12 0", 't'},
		{"12 (a) S (b) R 1 12", 'R'},
		{"12 (name)", 0},
		{"12 (name) ", 0},
		{"", 0},
	} {
		if got := procState([]byte(tt.stat)); got != tt.want {
			t.Errorf("procState(%q) = %q, want %q", tt.stat, got, tt.want)
		}
	}
}
