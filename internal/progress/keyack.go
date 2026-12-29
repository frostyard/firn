package progress

import "context"

// WaitForKeyAcknowledgement forwards progress, but holds the producer after
// delivering RecoveryKey until the interactive UI closes ack or ctx is
// canceled. A canceled wait is not a delivery error: the producer must check
// ctx after emitting the key and report cancellation as a normal step error.
func WaitForKeyAcknowledgement(ctx context.Context, out Emitter, ack <-chan struct{}) Emitter {
	return EmitterFunc(func(e Event) error {
		if err := out.Emit(e); err != nil {
			return err
		}
		if _, ok := e.(RecoveryKey); !ok {
			return nil
		}
		select {
		case <-ack:
		case <-ctx.Done():
		}
		return nil
	})
}
