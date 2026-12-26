package recipe

import (
	"errors"
	"os"
	"strings"
)

// ReadSecretFile reads a plaintext secret, removing all trailing CR and LF
// bytes. Validation and the installer must use the same bytes.
func ReadSecretFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	secret := strings.TrimRight(string(data), "\r\n")
	if secret == "" {
		return "", errors.New("secret file is empty after removing trailing line endings")
	}
	return secret, nil
}

func checkSecretFile(path, field string, validate func(string) error, add func(code, field, format string, args ...any)) {
	if !checkFile(path, field, true, add) {
		return
	}
	secret, err := ReadSecretFile(path)
	if err == nil && validate != nil {
		err = validate(secret)
	}
	if err != nil {
		add(CodeSecretFile, field, "%v", err)
	}
}

// ValidateMOKPassword checks text typed directly into a frontend. Shim
// 15.8's MokManager.c (match_password) narrows each CHAR16 to one byte on
// the crypt path; mokutil 0.7.2 hashes the argv bytes instead. Printable
// ASCII survives both paths and excludes control keys handled by get_line.
func ValidateMOKPassword(password string) error {
	if strings.Trim(password, " ") == "" {
		return errors.New("a MOK password is required")
	}
	for i := range len(password) {
		if password[i] < ' ' || password[i] > '~' {
			return errors.New("MOK password must use printable ASCII characters only")
		}
	}
	// MokManager's get_password reads at most PASSWORD_MAX characters.
	// At this point one byte is one character.
	if len(password) > 256 {
		return errors.New("MOK password must be at most 256 characters")
	}
	return nil
}
