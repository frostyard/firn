package progress

import "context"

// WaitForKeyAcknowledgement forwards progress, but holds the producer after
// delivering RecoveryKey until the interactive UI closes ack or ctx is
// canceled. The pipeline emits the key before LUKS formatting.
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
			// If cancel and acknowledgement race, honor the cancellation.
		case <-ctx.Done():
		}
		return ctx.Err()
	})
}
