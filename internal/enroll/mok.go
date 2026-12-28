// Ported from frostyard/snosi (GPL-3.0-only), shared/native-installer/tree/usr/libexec/snosi-install (mok_import).
package enroll

import (
	"bytes"
	"context"
	"fmt"
	"os"

	"github.com/frostyard/firn/internal/recipe"
	"github.com/frostyard/firn/internal/runner"
)

// StageMOK stages a certificate for shim's MokManager on the next boot.
// mokutil requires the plaintext password on argv while generating its hash;
// it is briefly visible to other local processes through /proc and ps.
func StageMOK(ctx context.Context, r *runner.Runner, certPath, passwordFile string) error {
	if _, err := os.Stat(certPath); err != nil {
		return fmt.Errorf("enroll: MOK certificate not found: %s: %w", certPath, err)
	}
	password, err := recipe.ReadSecretFile(passwordFile)
	if err != nil {
		return fmt.Errorf("enroll: read MOK password file: %w", err)
	}
	if err := recipe.ValidateMOKPassword(password); err != nil {
		return fmt.Errorf("enroll: MOK password: %w", err)
	}
	hash, err := r.Run(ctx, "mokutil", "--generate-hash="+password)
	if err != nil {
		return fmt.Errorf("enroll: mokutil --generate-hash: %w", err)
	}
	hashFile, err := os.CreateTemp("", "firn-enroll-mok-hash-")
	if err != nil {
		return fmt.Errorf("enroll: MOK hash scratch file: %w", err)
	}
	hashPath := hashFile.Name()
	defer os.Remove(hashPath)
	if err := hashFile.Chmod(0o600); err != nil {
		hashFile.Close()
		return fmt.Errorf("enroll: chmod MOK hash file: %w", err)
	}
	if _, err := hashFile.Write(hash); err != nil {
		hashFile.Close()
		return fmt.Errorf("enroll: write MOK hash file: %w", err)
	}
	if err := hashFile.Close(); err != nil {
		return fmt.Errorf("enroll: close MOK hash file: %w", err)
	}

	// mokutil wants DER; the shipped cert is PEM.
	der, err := os.CreateTemp("", "firn-enroll-mok-*.der")
	if err != nil {
		return fmt.Errorf("enroll: MOK DER scratch file: %w", err)
	}
	derPath := der.Name()
	der.Close()
	defer os.Remove(derPath)
	if _, err := r.Run(ctx, "openssl", "x509", "-in", certPath, "-outform", "DER", "-out", derPath); err != nil {
		return fmt.Errorf("enroll: openssl x509 DER conversion: %w", err)
	}
	if _, err := r.Run(ctx, "mokutil", "--import", derPath, "--hash-file", hashPath); err != nil {
		return fmt.Errorf("enroll: mokutil --import: %w", err)
	}
	// mokutil also succeeds without staging a request, for example when the
	// key is already enrolled. MokManager then does not open at the next boot,
	// and the setting below would stay for a later, unrelated request.
	pending, err := r.Run(ctx, "mokutil", "--list-new")
	if err != nil {
		return fmt.Errorf("enroll: mokutil --list-new: %w", err)
	}
	if len(bytes.TrimSpace(pending)) == 0 {
		return nil
	}

	// MokManager deletes the request before it shows anything, and gives up
	// after 10 seconds by default; the installed system then does not start.
	// -1 opens its menu without a countdown. A restart at the menu still
	// loses the request.
	//
	// MokManager clears the setting when it reads it. With a MokManager
	// password it never does (shim 16.1), so the setting stays, and a later
	// request opens without a countdown once that password is removed. firn
	// cannot avoid this: the password is not visible from Linux. "mokutil
	// --timeout 10" clears the setting; the Secure Boot guide says so.
	if _, err := r.Run(ctx, "mokutil", "--timeout", "-1"); err != nil {
		return fmt.Errorf("enroll: mokutil --timeout: %w", err)
	}
	return nil
}
