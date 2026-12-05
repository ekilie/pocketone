// Package sesv1 is the mail.feedback.ses/v1 contract: where Amazon SNS delivers SES bounce and complaint
// notifications for an app. Its provider checks each delivery and raises mail.feedback/v1 events.
//
// A wire contract at /api/_c/mail.feedback.ses/v1. Its operation is public: deliveries are checked by their SNS
// signature.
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
//contract:scope public
//contract:js hooks
type Receiver interface {
	// SNS takes an Amazon SNS HTTPS delivery: a subscription confirmation (confirmed) or an SES bounce or complaint
	// notification (raised as mail.feedback/v1 events). Point an SNS HTTPS subscription here.
	//
	//op: POST sns scope=public
	SNS(ctx context.Context, a extkit.Auth, in extkit.RawIn) (Ack, error)
}

// Ack is a receipt.
type Ack struct {
	Accepted int `json:"accepted"` // events raised
}
