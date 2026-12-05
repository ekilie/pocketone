package bulkmail

import (
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	feedbackv1 "pocketone.dev/ext/contracts/mail/feedback/v1"
)

// campaignHeader is put on every campaign message, so a provider's report can name the campaign it was about.
const campaignHeader = "X-Bulkmail-Campaign"

// handleFeedback acts on one mail.feedback/v1 event: a permanent bounce or a complaint suppresses the address, credited
// to the campaign it was about; an unsubscribe suppresses it as unsubscribed. Soft bounces are only logged.
func (bm *BulkMail) handleFeedback(e *feedbackv1.Event) error {
	switch e.Kind {
	case feedbackv1.Bounce:
		if !e.Permanent {
			bm.app.Logger().Info("bulkmail: soft bounce, not suppressed", "email", e.Email, "source", e.Source,
				"campaign", bm.campaignFor(e))
			return nil
		}
		return bm.Feedback(e.Email, ReasonBounced, e.Source, bm.campaignFor(e))
	case feedbackv1.Complaint:
		return bm.Feedback(e.Email, ReasonComplained, e.Source, bm.campaignFor(e))
	case feedbackv1.Unsubscribe:
		return bm.Unsubscribe(e.Email, bm.campaignFor(e), e.Source)
	}
	return nil
}

// campaignFor is the campaign a report is about, or "": the X-Bulkmail-Campaign header when the provider returned the
// headers, else the send whose Message-ID it names, else the campaign that last mailed the address in the past week.
func (bm *BulkMail) campaignFor(e *feedbackv1.Event) string {
	if id := e.Header(campaignHeader); id != "" {
		return id
	}
	var id string
	if e.MessageID != "" {
		_ = bm.app.DB().Select("campaign").From(SendsCollection).
			Where(dbx.HashExp{"message_id": e.MessageID}).Limit(1).Row(&id)
		if id != "" {
			return id
		}
	}
	since := time.Now().UTC().Add(-7 * 24 * time.Hour).Format(types.DefaultDateLayout)
	_ = bm.app.DB().Select("campaign").From(SendsCollection).
		Where(dbx.HashExp{"email": NormalizeEmail(e.Email), "status": SendSent}).
		AndWhere(dbx.NewExp("sent_at >= {:since}", dbx.Params{"since": since})).
		OrderBy("sent_at DESC").Limit(1).Row(&id)
	return id
}
