package common

import (
	"io"
	"os"
	"sync/atomic"
)

// bestEffortWriter forwards writes to an underlying writer until the first
// write fails, then drops all further output while reporting success. It is
// used to stream a child command's output to this process's stdout or stderr
// so that a closed terminal or ssh session does not stop the copy of the
// child's output and kill the child with SIGPIPE on its next write
type bestEffortWriter struct {
	writer io.Writer
	failed atomic.Bool
}

// Write writes p to the underlying writer, always reporting the full length
// of p as written and no error
func (w *bestEffortWriter) Write(p []byte) (int, error) {
	if w.failed.Load() {
		return len(p), nil
	}
	if _, err := w.writer.Write(p); err != nil {
		w.failed.Store(true)
	}
	return len(p), nil
}

// streamStdout returns a writer streaming to os.Stdout that drops output once
// a write to os.Stdout fails
func streamStdout() io.Writer {
	return &bestEffortWriter{writer: os.Stdout}
}

// streamStderr returns a writer streaming to os.Stderr that drops output once
// a write to os.Stderr fails
func streamStderr() io.Writer {
	return &bestEffortWriter{writer: os.Stderr}
}
