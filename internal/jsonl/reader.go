// Package jsonl provides bounded line reading for local journals.
package jsonl

import (
	"bufio"
	"errors"
	"io"
)

// MaxLine is the maximum record size, excluding its newline.
const MaxLine = 64 * 1024 * 1024

// Reader reads records without retaining bytes from an oversized record.
type Reader struct {
	r       *bufio.Reader
	limit   int
	line    []byte
	err     error
	skipped int
	tooLong bool
}

func NewReader(r io.Reader, limit int) *Reader {
	return &Reader{r: bufio.NewReader(r), limit: limit}
}

// Scan advances by one physical line, including lines over the limit.
func (r *Reader) Scan() bool {
	if r.err != nil {
		return false
	}
	r.line = r.line[:0]
	r.tooLong = false
	for {
		part, err := r.r.ReadSlice('\n')
		if len(part) > 0 && part[len(part)-1] == '\n' {
			part = part[:len(part)-1]
		}
		if !r.tooLong {
			// Retain at most one extra byte until the line ends: it may be
			// the CR in a CRLF terminator, even across buffer boundaries.
			remaining := r.limit - len(r.line)
			if len(part) > remaining && len(part)-remaining > 1 {
				r.tooLong = true
				r.line = r.line[:0]
			} else {
				r.line = append(r.line, part...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			r.err = err
			return false
		}
		if errors.Is(err, io.EOF) && len(part) == 0 && !r.tooLong && len(r.line) == 0 {
			return false
		}
		if !r.tooLong && len(r.line) > 0 && r.line[len(r.line)-1] == '\r' {
			r.line = r.line[:len(r.line)-1]
		}
		if !r.tooLong && len(r.line) > r.limit {
			r.tooLong = true
			r.line = r.line[:0]
		}
		if r.tooLong {
			r.skipped++
		}
		return true
	}
}

func (r *Reader) Bytes() []byte   { return r.line }
func (r *Reader) Oversized() bool { return r.tooLong }
func (r *Reader) Skipped() int    { return r.skipped }
func (r *Reader) Err() error      { return r.err }
