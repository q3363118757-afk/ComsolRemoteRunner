//go:build windows

package config

import (
	"encoding/base64"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const dpapiPrefix = "dpapi:"

// ProtectSecret encrypts plaintext using Windows DPAPI (CurrentUser scope).
func ProtectSecret(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	in := []byte(plain)
	var inBlob windows.DataBlob
	inBlob.Size = uint32(len(in))
	inBlob.Data = &in[0]

	var outBlob windows.DataBlob
	err := windows.CryptProtectData(&inBlob, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &outBlob)
	if err != nil {
		return "", fmt.Errorf("DPAPI encrypt failed: %w", err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))

	encrypted := unsafe.Slice(outBlob.Data, outBlob.Size)
	return dpapiPrefix + base64.StdEncoding.EncodeToString(encrypted), nil
}

// UnprotectSecret decrypts a Windows DPAPI protected string.
// If the value is not prefixed with "dpapi:", it is returned as-is for migration compatibility.
func UnprotectSecret(stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	if !strings.HasPrefix(stored, dpapiPrefix) {
		return stored, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, dpapiPrefix))
	if err != nil {
		return "", fmt.Errorf("decode secret base64: %w", err)
	}
	if len(raw) == 0 {
		return "", nil
	}
	var inBlob windows.DataBlob
	inBlob.Size = uint32(len(raw))
	inBlob.Data = &raw[0]

	var outBlob windows.DataBlob
	err = windows.CryptUnprotectData(&inBlob, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &outBlob)
	if err != nil {
		return "", fmt.Errorf("DPAPI decrypt failed: %w", err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))

	plain := unsafe.Slice(outBlob.Data, outBlob.Size)
	return string(plain), nil
}
