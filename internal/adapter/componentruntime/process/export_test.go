package process

import "time"

// SetIssuerClock は、テストで X509Issuer の時計を差し替える。
func SetIssuerClock(i *X509Issuer, now func() time.Time) { i.now = now }
