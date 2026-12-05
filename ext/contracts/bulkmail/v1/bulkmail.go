// Package bulkmailv1 is the bulkmail/v1 contract: campaigns to many recipients, sent at a safe pace. Campaigns are
// records in the provider's collection (created and edited with PocketBase's records API); this contract runs them:
// count an audience, start, pause, resume, cancel, preview and test a campaign, preview a footer, and fire a template. Unsubscribes and bounces are
// mail.suppression/v1 and mail.feedback/v1.
//
// A wire contract at /api/_c/bulkmail/v1.
package bulkmailv1

//go:generate go run pocketone.dev/ext/contracts/cmd/contractgen

import (
	"context"
	"encoding/json"

	"pocketone.dev/ext/extkit"
)

// Campaigns runs an app's bulk mail campaigns.
//
//contract:id bulkmail/v1
//contract:kind wire
//contract:js hooks
type Campaigns interface {
	// Count says how many recipients an audience reaches, how many of them are suppressed, and a few sample addresses.
	//
	//op: POST count read
	Count(ctx context.Context, a extkit.Auth, in CountInput) (CountResult, error)

	// Start queues a campaign's recipients and starts sending (Limit > 0: at most that many new recipients).
	//
	//op: POST start
	Start(ctx context.Context, a extkit.Auth, in StartInput) (Campaign, error)

	// Pause stops sending a campaign; Resume carries on.
	//
	//op: POST pause
	Pause(ctx context.Context, a extkit.Auth, in Ref) (Campaign, error)

	// Resume carries on sending a paused campaign.
	//
	//op: POST resume
	Resume(ctx context.Context, a extkit.Auth, in Ref) (Campaign, error)

	// Cancel stops a campaign for good; recipients not yet sent to are dropped.
	//
	//op: POST cancel
	Cancel(ctx context.Context, a extkit.Auth, in Ref) (Campaign, error)

	// Preview renders a campaign's message for one recipient (the first in its audience when Email is empty).
	//
	//op: POST preview read
	Preview(ctx context.Context, a extkit.Auth, in PreviewInput) (Preview, error)

	// PreviewFooter renders a campaign footer template for a sample recipient, before it's saved: the settings page's
	// live preview. An empty Footer renders the app's default. A template that can't be used is reported in Error.
	//
	//op: POST preview-footer read
	PreviewFooter(ctx context.Context, a extkit.Auth, in FooterInput) (FooterPreview, error)

	// Test sends a campaign's message to one address, marked as a test.
	//
	//op: POST test
	Test(ctx context.Context, a extkit.Auth, in TestInput) (Sent, error)

	// Trigger fires a template (a campaign with status template): a copy of it, with Vars merged in, is scheduled
	// Hold from now. A Key makes it once-only: triggering the same template with the same key again returns the first
	// run and sends nothing.
	//
	//op: POST trigger
	Trigger(ctx context.Context, a extkit.Auth, in TriggerInput) (Campaign, error)
}

// TriggerInput fires a template.
type TriggerInput struct {
	Template string         `json:"template"`       // the template's name or record id
	Key      string         `json:"key,omitempty"`  // once-only key, such as the id of the record the mail is about
	Vars     map[string]any `json:"vars,omitempty"` // merged over the template's vars
	Hold     string         `json:"hold,omitempty"` // how long to wait before sending, such as "10m" (default: none)
}

// CountInput is an audience, in the provider's audience shape (see its README).
type CountInput struct {
	Audience      json.RawMessage `json:"audience"`
	Transactional bool            `json:"transactional,omitempty"` // count as a transactional campaign would: unsubscribed addresses still count
	Topic         string          `json:"topic,omitempty"`         // count as a campaign about this topic would: its unsubscribes don't count
}

// CountResult is an audience's size.
type CountResult struct {
	Count      int      `json:"count"`
	Suppressed int      `json:"suppressed"`
	Sample     []string `json:"sample"`
}

// Ref names a campaign (its record id).
type Ref struct {
	Campaign string `json:"campaign"`
}

// StartInput starts a campaign.
type StartInput struct {
	Campaign string `json:"campaign"`
	Limit    int    `json:"limit,omitempty"`
}

// Campaign is the campaign's record after the action, as PocketBase's records API returns it.
type Campaign struct {
	Campaign json.RawMessage `json:"campaign"`
}

// PreviewInput picks the recipient to render for.
type PreviewInput struct {
	Campaign string `json:"campaign"`
	Email    string `json:"email,omitempty"`
}

// Preview is a rendered message.
type Preview struct {
	To      string            `json:"to"`
	From    string            `json:"from"`
	Subject string            `json:"subject"`
	HTML    string            `json:"html"`
	Text    string            `json:"text"`
	Headers map[string]string `json:"headers"`
}

// FooterInput is a footer to preview and the postal address to show in it.
type FooterInput struct {
	Footer        string `json:"footer"`
	PostalAddress string `json:"postalAddress"`
}

// FooterPreview is a rendered footer, as it ends the HTML and the text part of a message.
type FooterPreview struct {
	HTML  string `json:"html"`
	Text  string `json:"text"`
	Error string `json:"error,omitempty"` // why the footer can't be saved (it's still rendered when it parses)
}

// TestInput is where a test message goes.
type TestInput struct {
	Campaign string `json:"campaign"`
	To       string `json:"to"`
}

// Sent says a message went out.
type Sent struct {
	Sent bool `json:"sent"`
}
