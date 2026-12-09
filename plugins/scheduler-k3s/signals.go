package scheduler_k3s

import (
	"os"
	"os/signal"
	"syscall"
)

// ignoreBrokenPipe keeps a long-running command running when its output is
// closed, such as when the ssh session that started it drops, so that a
// write to stdout or stderr fails instead of killing the process with
// SIGPIPE and skipping its deferred cleanup. The signal is received on a
// channel that is never read rather than ignored, so child processes still
// start with the default SIGPIPE behaviour.
func ignoreBrokenPipe() {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
}
