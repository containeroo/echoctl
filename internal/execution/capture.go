package execution

import "github.com/containeroo/echo/pkg/protocol"

// tailBuffer retains only the last limit bytes of a stream.
type tailBuffer struct {
	// limit bounds the number of retained diagnostic bytes.
	limit int
	// data contains the most recent bytes.
	data []byte
}

// Write captures the bounded tail without changing the original output stream.
func (b *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if n >= b.limit {
		b.data = append(b.data[:0], p[n-b.limit:]...)
		return n, nil
	}

	if excess := len(b.data) + n - b.limit; excess > 0 {
		copy(b.data, b.data[excess:])
		b.data = b.data[:len(b.data)-excess]
	}

	b.data = append(b.data, p...)

	return n, nil
}

// message returns valid bounded plain text even when the stream contains binary data.
func (b *tailBuffer) message() string {
	return protocol.CleanMessage(string(b.data))
}
