package bulkmail

import (
	"sync/atomic"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/mailer"
)

// duringSendMailer runs during on the first message it's handed, as a superuser acting while that send is in flight.
type duringSendMailer struct {
	sent   *atomic.Int32
	during func()
}

func (m duringSendMailer) Send(*mailer.Message) error {
	if m.sent.Add(1) == 1 {
		m.during()
	}
	return nil
}

// A superuser's Pause or Cancel made while a message is being sent sticks: the engine's own writes after the send
// (counters, brakes, done) don't put the old status back, and nothing more goes out.
func TestStatusChangeDuringSendSticks(t *testing.T) {
	cases := []struct {
		name   string
		act    func(bm *BulkMail, id string) (*core.Record, error)
		status string
		reason string
	}{
		{"pause", (*BulkMail).Pause, StatusPaused, "Paused by a superuser."},
		{"cancel", (*BulkMail).Cancel, StatusCanceled, "Canceled by a superuser."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sent atomic.Int32
			var bm *BulkMail
			var campaignId string
			var actErr error
			app, bm := newApp(t, Config{Rate: 1000, Mailer: func(core.App) mailer.Mailer {
				return duringSendMailer{&sent, func() { _, actErr = tc.act(bm, campaignId) }}
			}})
			if len(verifiedUsers(t, app)) < 2 {
				t.Fatal("need at least 2 recipients")
			}
			c := newCampaign(t, app, nil)
			campaignId = c.Id
			if _, err := bm.Start(c.Id); err != nil {
				t.Fatal(err)
			}
			drain(t, bm)
			if actErr != nil {
				t.Fatalf("%s during send: %v", tc.name, actErr)
			}

			c, _ = bm.campaign(c.Id)
			if c.GetString("status") != tc.status || c.GetString("status_reason") != tc.reason {
				t.Fatalf("after %s during a send: status %s %q, want %s %q", tc.name,
					c.GetString("status"), c.GetString("status_reason"), tc.status, tc.reason)
			}
			if n := sent.Load(); n != 1 {
				t.Fatalf("mailer got %d messages after %s, want only the one in flight", n, tc.name)
			}
			if c.GetInt("sent") != 1 {
				t.Fatalf("counters: sent=%d, want 1", c.GetInt("sent"))
			}
			if tc.status == StatusCanceled && c.GetDateTime("finished_at").IsZero() {
				t.Fatal("cancel: finished_at cleared")
			}
		})
	}
}
