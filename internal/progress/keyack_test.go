package progress

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

func TestWaitForKeyAcknowledgement(t *testing.T) {
	for _, end := range []string{"acknowledge", "cancel"} {
		t.Run(end, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				ack := make(chan struct{})
				out := NewChannel(1)
				emit := WaitForKeyAcknowledgement(ctx, out, ack)

				info := Info{Message: "before the key"}
				if err := emit.Emit(info); err != nil || <-out.Events() != info {
					t.Fatalf("ordinary progress must pass through without a wait: %v", err)
				}

				key := RecoveryKey{Key: "cbdefghijklnrtuvvutrnlkjihgfedbc"}
				result := make(chan error, 1)
				go func() { result <- emit.Emit(key) }()
				synctest.Wait()
				if got := <-out.Events(); got != key {
					t.Fatal("emitter did not deliver the key before waiting")
				}
				select {
				case err := <-result:
					t.Fatalf("key delivery returned before acknowledgement or cancellation: %v", err)
				default:
				}
				if end == "acknowledge" {
					close(ack)
				} else {
					cancel()
				}
				if err := <-result; err != nil {
					t.Fatalf("successfully delivered key must not return an emitter error: %v", err)
				}

				// Even after cancellation the caller can send a terminal event.
				finished := Error{Code: CodeStepFailed, Message: "stopped"}
				if err := emit.Emit(finished); err != nil || <-out.Events() != finished {
					t.Fatalf("terminal progress did not pass through: %v", err)
				}
				if err := out.Close(); err != nil {
					t.Fatalf("stream did not end cleanly: %v", err)
				}
			})
		})
	}
}

func TestWaitForKeyAcknowledgementPreservesDeliveryError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		out := NewChannel(1)
		_ = out.Close()
		emit := WaitForKeyAcknowledgement(t.Context(), out, make(chan struct{}))
		if err := emit.Emit(RecoveryKey{Key: "cbdefghijklnrtuvvutrnlkjihgfedbc"}); !errors.Is(err, ErrEmitterClosed) {
			t.Fatalf("failed delivery must return immediately with the underlying error: %v", err)
		}
	})
}
