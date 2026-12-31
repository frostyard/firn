package bootcimg

import (
	"errors"
	"fmt"
	"slices"
	"testing"
)

func TestVerifiedUnlockRef(t *testing.T) {
	const key = "/keys/cosign.pub"
	ref := "ghcr.io/frostyard/snow@" + remoteDigest
	for _, tc := range []struct {
		name, label, digest, key string
		verifyErr                error
		wantVerify, supported    bool
	}{
		{name: "exact signed digest", label: "1", digest: remoteDigest, key: key, wantVerify: true, supported: true},
		{name: "unsigned", label: "1", digest: remoteDigest},
		{name: "different digest", label: "1", digest: localDigest, key: key},
		{name: "unknown version", label: "2", digest: remoteDigest, key: key},
		{name: "failed verification", label: "1", digest: remoteDigest, key: key, wantVerify: true, verifyErr: errors.New("rejected")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls [][]string
			metadata := fmt.Appendf(nil, `{"Digest":%q,"Labels":{%q:%q}}`, tc.digest, UnlockLayoutLabel, tc.label)
			r := verifyRunner(t, metadata, nil, nil, errors.New("not cached"), func([]string) error {
				return tc.verifyErr
			}, &calls)
			candidate := Source{Ref: ref, Labels: map[string]string{UnlockLayoutLabel: "1"}, Pinned: true, Inspected: true}
			got := VerifiedUnlockRef(t.Context(), r, candidate, tc.key)
			if (got != "") != tc.supported || got != "" && got != ref {
				t.Fatalf("verified unlock ref = %q, supported = %t", got, tc.supported)
			}
			want := []string{"cosign", "verify", "--key", key, ref}
			if slices.ContainsFunc(calls, func(argv []string) bool { return slices.Equal(argv, want) }) != tc.wantVerify {
				t.Fatalf("commands %q, want verification of exact digest = %t", calls, tc.wantVerify)
			}
		})
	}
}
