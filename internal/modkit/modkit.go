// Package modkit holds the module's side of the core's wire protocol: the context token
// header and the event payload. Event signatures are checked with the core's public kit
// (modulekit.VerifyWebhookSender), so the module follows the core's wire format.
//
// Packaging and signing are not here: cmd/discovery uses the core's public kit,
// pkg/modulekit, so the package is checked and signed exactly as the core verifies it.
package modkit

// ContextHeader carries a frame's context token on a module's calls back to the core.
const ContextHeader = "X-Togavsu-Context-Token"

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
