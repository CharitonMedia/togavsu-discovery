// Package modkit holds the module's side of the core's wire protocol: the context token
// header and the webhook signature format the core sends (sha256= + hex HMAC-SHA256 of the
// raw body; CORE-36).
//
// Packaging and signing are not here: cmd/discovery uses the core's public kit,
// pkg/modulekit, so the package is checked and signed exactly as the core verifies it.
package modkit

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// ContextHeader carries a frame's context token on a module's calls back to the core.
const ContextHeader = "X-Togavsu-Context-Token"

// SignatureHeader carries the webhook signature: sha256= plus lowercase hex HMAC-SHA256 of
// the raw body under the module's webhook secret (CORE-36).
const SignatureHeader = "X-Togavsu-Signature"

// EventPayload is what a module receives for one event.
type EventPayload struct {
	ID         string `json:"id"`
	Action     string `json:"action"`
	RecordType string `json:"record_type"`
	RecordID   string `json:"record_id"`
	MatterID   string `json:"matter_id,omitempty"`
	OccurredAt string `json:"occurred_at"`
	Module     string `json:"module"`
}

// SignWebhook returns the signature header value for body (tests and the fake core use
// it to send events the way the core does). at is unused; kept so call sites compile.
func SignWebhook(secret string, at time.Time, body []byte) string {
	_ = at
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifyWebhook checks a signature header against body. now and toleranceSeconds are
// unused under the sha256= format (no embedded timestamp).
func VerifyWebhook(secret, header string, body []byte, now time.Time, toleranceSeconds int64) error {
	_ = now
	_ = toleranceSeconds
	if secret == "" || !strings.HasPrefix(header, "sha256=") || len(header) != len("sha256=")+64 {
		return errors.New("malformed webhook signature")
	}
	want := SignWebhook(secret, time.Time{}, body)
	if !hmac.Equal([]byte(want), []byte(header)) {
		return errors.New("webhook signature doesn't match")
	}
	return nil
}
