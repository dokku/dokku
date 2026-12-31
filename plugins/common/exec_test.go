package common

import (
	"context"
	"runtime"
	"testing"
	"time"
)

func TestCallExecCommandWithContextStopsSignalHandling(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := 0; i < 50; i++ {
		_, _ = CallExecCommandWithContext(context.Background(), ExecCommandInput{
			Command: "true",
		})
	}

	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine()-before >= 10 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if leaked := runtime.NumGoroutine() - before; leaked >= 10 {
		t.Errorf("%d goroutines are left waiting for a signal after the calls returned", leaked)
	}
}
