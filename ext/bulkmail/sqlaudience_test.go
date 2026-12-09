package bulkmail

import (
	"strings"
	"testing"

	"ganigeorgiev.com/pocketbase/dbx"
)

// A campaign with an SQL audience renders every column of each person's row in a real send, as in Preview, not
// just email and id: the row is saved on the send when it's queued.
func TestSQLAudienceColumnsReachRealSends(t *testing.T) {
	for _, withID := range []bool{true, false} {
		name := "with id"
		if !withID {
			name = "without id"
		}
		t.Run(name, func(t *testing.T) {
			app, bm := newApp(t, Config{Rate: 1000})
			users := verifiedUsers(t, app)
			first := users[0]
			cols := "email, id"
			if !withID {
				cols = "email"
			}
			c := newCampaign(t, app, map[string]any{
				"audience": map[string]any{"sql": "SELECT " + cols + ", CASE WHEN id = '" + first.Id +
					"' THEN 'inst-a, inst-b' END AS instances FROM users WHERE verified = 1"},
				"html": "<p>[{{record.instances}}]{{if record.instances}} has-instances{{else}} no-instances{{end}}</p>",
			})

			if _, err := bm.Start(c.Id); err != nil {
				t.Fatal(err)
			}
			drain(t, bm)

			if n := app.TestMailer.TotalSend(); n != len(users) {
				t.Fatalf("sent %d, want %d", n, len(users))
			}
			for _, m := range app.TestMailer.Messages() {
				body := strings.SplitN(m.HTML, "<div", 2)[0]
				if m.To[0].Address == first.Email() {
					if !strings.Contains(body, "[inst-a, inst-b] has-instances") {
						t.Errorf("first user's mail lacks the column: %s", body)
					}
				} else if !strings.Contains(body, "[] no-instances") {
					t.Errorf("%s: want the else branch: %s", m.To[0].Address, body)
				}
			}

			// the saved row leaves email to the send's own field
			var data string
			if err := app.DB().Select("data").From(SendsCollection).
				Where(dbx.HashExp{"campaign": c.Id, "email": strings.ToLower(first.Email())}).Row(&data); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(data, `"email"`) || !strings.Contains(data, "inst-a, inst-b") {
				t.Errorf("saved data = %s", data)
			}
		})
	}
}
