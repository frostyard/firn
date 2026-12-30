package runner

import (
	"bytes"
	"context"
	"io"
	"sync"
)

type outputKey struct{}

type observedOutput struct {
	stdout, stderr io.Writer
}

// RunObserved runs a command like Run, but also delivers complete lines
// from stdout and stderr while it runs. observe is called serially; stdout
// and stderr need not arrive in the order the child wrote them. Returning
// output and capturing stderr in the error work as in Run.
func (r *Runner) RunObserved(ctx context.Context, observe func(stderr bool, line string), name string, args ...string) ([]byte, error) {
	var mu sync.Mutex
	writer := func(stderr bool) io.Writer {
		return &lineWriter{line: func(s string) {
			mu.Lock()
			defer mu.Unlock()
			observe(stderr, s)
		}}
	}
	return r.exec(context.WithValue(ctx, outputKey{}, observedOutput{writer(false), writer(true)}), name, args...)
}

// ObservedOutput exposes the line observers to the real and fake runners.
// Fake tools can write to these while running, independent of their return.
func ObservedOutput(ctx context.Context) (stdout, stderr io.Writer, ok bool) {
	o, ok := ctx.Value(outputKey{}).(observedOutput)
	return o.stdout, o.stderr, ok
}

// A noisy tool must not prevent subsequent useful lines from being seen.
// Discard an oversized line through its newline rather than interpreting
// a partial record as a valid signal.
type lineWriter struct {
	line func(string)
	buf  []byte
	skip bool
}

func (w *lineWriter) Write(p []byte) (int, error) {
	const maxLine = 4096
	n := len(p)
	for len(p) > 0 {
		part, rest, end := bytes.Cut(p, []byte{'\n'})
		p = rest
		if !w.skip && len(w.buf)+len(part) <= maxLine {
			w.buf = append(w.buf, part...)
		} else {
			w.skip = true
		}
		if end {
			if !w.skip {
				w.line(string(bytes.TrimSuffix(w.buf, []byte{'\r'})))
			}
			w.buf = w.buf[:0]
			w.skip = false
		}
	}
	return n, nil
}
