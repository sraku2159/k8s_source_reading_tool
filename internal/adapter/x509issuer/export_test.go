package x509issuer

import "time"

// SetClock は、テストで Issuer の時計を差し替える。
func SetClock(i *Issuer, now func() time.Time) { i.now = now }
