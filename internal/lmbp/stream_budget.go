package lmbp

import (
	"errors"
	"io"
)

// BoundedStream limits decoded response bytes across all events, including
// keepalives. Going over budget must surface as an error, never as clean EOF.
func BoundedStream(r io.Reader) io.Reader { return &boundedStream{r, 64 << 20} }

type boundedStream struct {
	r    io.Reader
	left int
}

func (b *boundedStream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if b.left == 0 {
		var probe [1]byte
		n, e := b.r.Read(probe[:])
		if n > 0 {
			return 0, errors.New("upstream stream exceeds byte limit")
		}
		return 0, e
	}
	n, e := b.r.Read(p[:min(len(p), b.left)])
	b.left -= n
	return n, e
}
