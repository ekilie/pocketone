// Package sesv1 is the mail.feedback.ses/v1 contract: where Amazon SNS delivers SES bounce and complaint
// notifications for an app. Its provider checks each delivery and raises mail.feedback/v1 events.
//
// A wire contract at /api/_c/mail.feedback.ses/v1. Its SNS operation is public (deliveries are checked by their SNS
// signature); the setup checklist, the test bounce and ticking steps are for superusers.
package sesv1

//go:generate go run pocketone.dev/ext/contracts/cmd/contractgen

import (
	"context"

	"pocketone.dev/ext/extkit"
)

// Receiver takes Amazon SNS deliveries of SES notifications.
//
//contract:id mail.feedback.ses/v1
//contract:kind wire
//contract:js hooks
type Receiver interface {
	// SNS takes an Amazon SNS HTTPS delivery: a subscription confirmation (confirmed) or an SES bounce or complaint
	// notification (raised as mail.feedback/v1 events). Point an SNS HTTPS subscription here.
	//
	//op: POST sns public proof=signature
	SNS(ctx context.Context, a extkit.Auth, in extkit.RawIn) (Ack, error)

	// Setup is the setup checklist: each step, whether it's done (checked where the app can see it, ticked by a
	// superuser where it can't), and what to do next.
	//
	//op: GET setup read
	Setup(ctx context.Context, a extkit.Auth) (Setup, error)

	// Test sends a message to the SES bounce simulator through the app's own mail settings. When its bounce comes back
	// through SNS, bounce reporting is verified.
	//
	//op: POST test
	Test(ctx context.Context, a extkit.Auth) (Setup, error)

	// Tick marks a step the app can't check (Manual) as done or not done.
	//
	//op: POST tick
	Tick(ctx context.Context, a extkit.Auth, in TickInput) (Setup, error)
}

// Setup is the setup checklist and where it stands.
type Setup struct {
	Steps    []Step `json:"steps"`
	Endpoint string `json:"endpoint"`           // the URL to subscribe in SNS
	Verified string `json:"verified,omitempty"` // when bounce reporting was last proven (RFC 3339), if it was
}

// Step is one step of the checklist.
type Step struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Body   []string `json:"body"`             // instructions, one paragraph each
	State  string   `json:"state"`            // done, todo, waiting or failed
	Detail string   `json:"detail"`           // how it stands, such as "Confirmed Dec 5 (topic …)"
	Manual bool     `json:"manual"`           // the app can't check it: a superuser ticks it (Tick)
	Action string   `json:"action,omitempty"` // the label of a button that runs it (Test), if any
}

// TickInput ticks or unticks a manual step.
type TickInput struct {
	Step string `json:"step"`
	Done bool   `json:"done"`
}

// Ack is a receipt.
type Ack struct {
	Accepted int `json:"accepted"` // events raised
}
