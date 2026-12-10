// Package totp checks six-digit RFC 6238 codes against a root-only seed with
// a replay ledger: each time step is accepted once, five misses in ten
// minutes lock the ledger for ten minutes.
package totp

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"mcpshka/internal/rootstate"
)

// Period is the RFC 6238 time step in seconds.
const Period int64 = 30

// Ledger is the replay state kept next to the seed.
type Ledger struct {
	Step     int64 `json:"step"`
	Failures int   `json:"failures"`
	Window   int64 `json:"window"`
	Blocked  int64 `json:"blocked"`
}

// Code is the six-digit HOTP value of secret at step.
func Code(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	h := hmac.New(sha1.New, secret)
	_, _ = h.Write(msg[:])
	result := h.Sum(nil)
	o := int(result[19] & 15)
	value := binary.BigEndian.Uint32(result[o:o+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", value%1000000)
}

// ReadSecret reads a base32 seed from a private root file with one link.
func ReadSecret(path string) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("TOTP not enrolled; configure locally as root")
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	meta, ok := st.Sys().(*syscall.Stat_t)
	if !ok || meta.Uid != 0 || meta.Nlink != 1 || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 128 {
		return nil, errors.New("unsafe TOTP secret")
	}
	raw, err := io.ReadAll(io.LimitReader(f, 129))
	if err != nil {
		return nil, err
	}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.TrimSpace(string(raw))))
	if err != nil || len(key) < 20 || len(key) > 64 {
		return nil, errors.New("invalid TOTP secret")
	}
	return key, nil
}

// Consume accepts code once: a step at or before the ledger's last accepted
// step is a replay. ±1 step of clock drift is tolerated.
func Consume(code string, now time.Time, secretPath, ledgerPath string) error {
	if len(code) != 6 {
		return errors.New("six-digit verification code required")
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return errors.New("six-digit verification code required")
		}
	}
	secret, err := ReadSecret(secretPath)
	if err != nil {
		return err
	}
	f, err := rootstate.OpenLocked(ledgerPath)
	if err != nil {
		return err
	}
	defer f.Close()
	var st Ledger
	meta, err := f.Stat()
	if err != nil {
		return err
	}
	if meta.Size() > 0 {
		raw, err := io.ReadAll(io.LimitReader(f, rootstate.MaxLocked+1))
		if err != nil || json.Unmarshal(raw, &st) != nil {
			return errors.New("TOTP replay ledger invalid: manual repair required")
		}
	}
	n := now.Unix()
	if st.Blocked > n {
		return errors.New("TOTP locked for repeated errors")
	}
	if st.Window == 0 || n-st.Window > 600 {
		st.Window = n
		st.Failures = 0
	}
	step := n / Period
	matched := int64(-1)
	for offset := int64(-1); offset <= 1; offset++ {
		s := step + offset
		if s < 1 || s <= st.Step {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(code), []byte(Code(secret, s))) == 1 {
			matched = s
		}
	}
	if matched < 0 {
		st.Failures++
		if st.Failures >= 5 {
			st.Blocked = n + 600
		}
		if err = rootstate.SaveJSON(f, st); err != nil {
			return err
		}
		return errors.New("verification code expired, incorrect, or already used")
	}
	st.Step, st.Failures, st.Blocked = matched, 0, 0
	return rootstate.SaveJSON(f, st)
}
