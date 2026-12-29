package installer

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/firn/internal/progress"
)

func TestGraphicalEncryptionChoice(t *testing.T) {
	for _, tc := range []struct {
		probe, initial, hint string
	}{
		{"on", "tpm2-luks", "TPM 2.0 detected. Encryption is on by default. Choose No encryption to turn it off."},
		{"off", "none", "No TPM 2.0 detected. Encryption is off by default. Choose Passphrase to encrypt without a TPM."},
	} {
		t.Run(tc.probe, func(t *testing.T) {
			a, _ := newTestApp(t, Options{TPM: tc.probe})
			ready(t, a)
			completeAnswers(a)
			a.goTo(pageSecurity)
			tt := ui.NewTester(a.view, 1120, 760)
			if a.c.encryption != tc.initial || !tt.HasText(tc.hint) {
				t.Fatalf("encryption = %q, want %q and the matching Security hint", a.c.encryption, tc.initial)
			}
			card, ok := tt.AccessByRole(ui.RoleRadio, "Automatic unlock with the TPM")
			if !ok || card.Disabled != (tc.probe == "off") {
				t.Fatal("TPM choice availability does not match the probe")
			}
			if err := tt.Click("No encryption"); err != nil {
				t.Fatal(err)
			}
			a.goTo(pageStorage)
			a.goTo(pageSecurity)
			a.goTo(pageReview)
			if !strings.Contains(string(a.reviewed), `encryption = "none"`) {
				t.Fatalf("No encryption did not survive navigation into the reviewed recipe: mode %q", a.c.encryption)
			}
			for _, e := range recordEvents(t, a) {
				if _, ok := e.(progress.RecoveryKey); ok {
					t.Fatal("unencrypted install disclosed a key")
				}
				if st, ok := e.(progress.StepStart); ok && (st.Name == "luks-format" || st.Name == "tpm-enroll") {
					t.Fatalf("unencrypted install ran %s", st.Name)
				}
			}
		})
	}
}

func TestRecoveryKeyGateWaitsForAcknowledgementOrCancellation(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop bool
	}{
		{"acknowledgement", false}, {"cancellation", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				ack := make(chan struct{})
				out := progress.NewChannel(1)
				emit := waitForKeyAcknowledgement(ctx, out, ack)
				result := make(chan error, 1)
				go func() { result <- emit.Emit(progress.RecoveryKey{Key: testRecoveryKey}) }()
				synctest.Wait()
				select {
				case event := <-out.Events():
					if event != (progress.RecoveryKey{Key: testRecoveryKey}) {
						t.Fatal("the dialog did not receive the recovery-key event")
					}
				default:
					t.Fatal("the key was not delivered before the wait")
				}
				select {
				case <-result:
					t.Fatal("the pipeline advanced before acknowledgement")
				default:
				}
				var want error
				if tc.stop {
					cancel()
					want = context.Canceled
				} else {
					close(ack)
				}
				if err := <-result; !errors.Is(err, want) {
					t.Fatalf("ending the wait returned %v, want %v", err, want)
				}
			})
		})
	}
}
