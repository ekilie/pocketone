package ses

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	feedbackv1 "pocketone.dev/ext/contracts/mail/feedback/v1"
)

type recipient struct {
	EmailAddress string `json:"emailAddress"`
}

// notification is an SES notification (identity notifications use notificationType, configuration-set event
// publishing uses eventType).
type notification struct {
	NotificationType string `json:"notificationType"`
	EventType        string `json:"eventType"`
	Bounce           *struct {
		BounceType        string      `json:"bounceType"` // Permanent, Transient, Undetermined
		BounceSubType     string      `json:"bounceSubType"`
		BouncedRecipients []recipient `json:"bouncedRecipients"`
		Timestamp         time.Time   `json:"timestamp"`
	} `json:"bounce"`
	Complaint *struct {
		ComplainedRecipients []recipient `json:"complainedRecipients"`
		Timestamp            time.Time   `json:"timestamp"`
	} `json:"complaint"`
	Mail struct {
		// Headers and CommonHeaders are there only when the identity has "Include original headers" on.
		Headers []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"headers"`
		CommonHeaders struct {
			MessageID string `json:"messageId"`
		} `json:"commonHeaders"`
	} `json:"mail"`
}

// raise turns one SES notification into mail.feedback/v1 events, one per recipient, carrying the original message's
// headers as SES returned them.
func (s *SES) raise(raw []byte) (int, error) {
	var n notification
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, fmt.Errorf("SES notification: %w", err)
	}
	event := func(kind, email string, at time.Time) *feedbackv1.Event {
		ev := &feedbackv1.Event{Kind: kind, Email: email, Source: Name, Time: at, MessageID: n.Mail.CommonHeaders.MessageID}
		for _, h := range n.Mail.Headers {
			ev.SetHeader(h.Name, h.Value)
		}
		return ev
	}
	kind := n.NotificationType
	if kind == "" {
		kind = n.EventType
	}
	var events []*feedbackv1.Event
	switch kind {
	case "Bounce":
		if n.Bounce == nil {
			return 0, nil
		}
		for _, r := range n.Bounce.BouncedRecipients {
			ev := event(feedbackv1.Bounce, r.EmailAddress, n.Bounce.Timestamp)
			ev.Permanent = n.Bounce.BounceType == "Permanent"
			events = append(events, ev)
		}
	case "Complaint":
		if n.Complaint == nil {
			return 0, nil
		}
		for _, r := range n.Complaint.ComplainedRecipients {
			events = append(events, event(feedbackv1.Complaint, r.EmailAddress, n.Complaint.Timestamp))
		}
	}
	if len(events) == 0 {
		return 0, nil
	}
	// any report proves reporting works for the way the app sends now; the test's bounce is only that proof
	st, err := s.loadState()
	if err != nil {
		return 0, err
	}
	var real []*feedbackv1.Event
	for _, ev := range events {
		if ev.Kind == feedbackv1.Bounce && isTest(st, ev.Email, ev.Header(probeHeader)) {
			continue
		}
		real = append(real, ev)
	}
	now := time.Now().UTC()
	if err := s.updateState(func(st *state) {
		st.LastReport = now
		st.VerifiedAt, st.VerifiedHost = now, s.smtpHost()
	}); err != nil {
		return 0, err
	}
	var errs []error
	for _, ev := range real {
		errs = append(errs, feedbackv1.Raise(s.app, ev))
	}
	return len(real), errors.Join(errs...)
}
