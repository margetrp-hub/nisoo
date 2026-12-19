//go:build windows

package main

import (
	"encoding/base64"
	"errors"
	"strings"
	"syscall"
	"unsafe"
)

const dpapiPrefix = "dpapi:v1:"

var (
	modCrypt32             = syscall.NewLazyDLL("crypt32.dll")
	modKernel32DPAPI       = syscall.NewLazyDLL("kernel32.dll")
	procCryptProtectData   = modCrypt32.NewProc("CryptProtectData")
	procCryptUnprotectData = modCrypt32.NewProc("CryptUnprotectData")
	procLocalFree          = modKernel32DPAPI.NewProc("LocalFree")
)

type winDataBlob struct {
	cbData uint32
	pbData *byte
}

func bytesToWinBlob(b []byte) winDataBlob {
	if len(b) == 0 {
		return winDataBlob{}
	}
	return winDataBlob{
		cbData: uint32(len(b)),
		pbData: &b[0],
	}
}

// protectDesktopSecret encrypts a secret for the current Windows user account
// using DPAPI (CryptProtectData, CRYPTPROTECT_UI_FORBIDDEN).
func protectDesktopSecret(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	inBytes := []byte(plaintext)
	inBlob := bytesToWinBlob(inBytes)
	var outBlob winDataBlob
	const cryptProtectUIForbidden = 0x1
	r1, _, callErr := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0,
		0,
		0,
		0,
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r1 == 0 {
		return "", callErr
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))
	cipher := unsafe.Slice(outBlob.pbData, int(outBlob.cbData))
	copied := make([]byte, len(cipher))
	copy(copied, cipher)
	return dpapiPrefix + base64.StdEncoding.EncodeToString(copied), nil
}

// unprotectDesktopSecret decrypts a Windows DPAPI blob produced by protectDesktopSecret.
func unprotectDesktopSecret(encoded string) (string, error) {
	trimmed := strings.TrimSpace(encoded)
	if !strings.HasPrefix(trimmed, dpapiPrefix) {
		return "", errors.New("unsupported protected secret format")
	}
	cipher, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(trimmed, dpapiPrefix))
	if err != nil {
		return "", err
	}
	if len(cipher) == 0 {
		return "", nil
	}
	inBlob := bytesToWinBlob(cipher)
	var outBlob winDataBlob
	const cryptProtectUIForbidden = 0x1
	r1, _, callErr := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0,
		0,
		0,
		0,
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r1 == 0 {
		return "", callErr
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))
	plain := unsafe.Slice(outBlob.pbData, int(outBlob.cbData))
	out := string(plain)
	// Wipe temporary decrypted buffer before LocalFree.
	for i := range plain {
		plain[i] = 0
	}
	return out, nil
}
