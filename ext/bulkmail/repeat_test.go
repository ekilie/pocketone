package bulkmail

import (
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

func TestRepeatingCampaign(t *testing.T) {
	start := time.Date(2026, 12, 8, 16, 0, 0, 0, time.UTC)
	clock := start.Add(-time.Hour)
	app, bm := newApp(t, Config{Rate: 1000, Now: func() time.Time { return clock }})
	users := verifiedUsers(t, app)
	c := newCampaign(t, app, map[string]any{
		"scheduled_at": start, "repeat_days": 7, "repeat_until": start.Add(15 * 24 * time.Hour),
	})
	if _, err := bm.Start(c.Id); err != nil {
		t.Fatal(err)
	}

	runs := []string{c.Id}
	for i, want := range []time.Time{start.Add(7 * 24 * time.Hour), start.Add(14 * 24 * time.Hour), {}} {
		clock = start.Add(time.Duration(i)*7*24*time.Hour + time.Minute)
		drain(t, bm)
		run, err := app.FindRecordById(CampaignsId, runs[i])
		if err != nil {
			t.Fatal(err)
		}
		if run.GetString("status") != StatusDone || run.GetInt("sent") != len(users) {
			t.Fatalf("run %d: %s, sent %d of %d", i, run.GetString("status"), run.GetInt("sent"), len(users))
		}
		nextId := run.GetString("repeat_next")
		if want.IsZero() {
			if nextId != "" {
				t.Fatalf("run %d: scheduled a run after repeat_until", i)
			}
			break
		}
		next, err := app.FindRecordById(CampaignsId, nextId)
		if err != nil {
			t.Fatalf("run %d: next run %q: %v", i, nextId, err)
		}
		if next.GetString("status") != StatusScheduled || !next.GetDateTime("scheduled_at").Time().Equal(want) ||
			next.GetString("subject") != c.GetString("subject") || next.GetInt("sent") != 0 || next.GetString("repeat_next") != "" {
			t.Fatalf("run %d: next run is %s at %s", i, next.GetString("status"), next.GetDateTime("scheduled_at"))
		}
		runs = append(runs, nextId)
	}
	if got := app.TestMailer.TotalSend(); got != 3*len(users) {
		t.Fatalf("sent %d messages, want %d (three runs)", got, 3*len(users))
	}

	// starting a finished run again ("send to new matches") doesn't fork the series
	if _, err := bm.Start(c.Id); err != nil {
		t.Fatal(err)
	}
	n, err := app.CountRecords(CampaignsId)
	if err != nil || n != 3 {
		t.Fatalf("%d campaigns after a restart, want 3: %v", n, err)
	}
}

func TestRepeatAfterALateStartKeepsTheTimeOfDay(t *testing.T) {
	sched := time.Date(2026, 12, 8, 16, 0, 0, 0, time.UTC)
	clock := sched.Add(9 * 24 * time.Hour) // started nine days late
	app, bm := newApp(t, Config{Rate: 1000, Now: func() time.Time { return clock }})
	c := newCampaign(t, app, map[string]any{"scheduled_at": sched, "repeat_days": 7})
	if _, err := bm.Start(c.Id); err != nil {
		t.Fatal(err)
	}
	c, _ = app.FindRecordById(CampaignsId, c.Id)
	next, err := app.FindRecordById(CampaignsId, c.GetString("repeat_next"))
	if err != nil {
		t.Fatal(err)
	}
	if want := sched.Add(14 * 24 * time.Hour); !next.GetDateTime("scheduled_at").Time().Equal(want) {
		t.Fatalf("next run at %s, want %s", next.GetDateTime("scheduled_at"), want)
	}
}

func TestRepeatValidation(t *testing.T) {
	app, bm := newApp(t, Config{Rate: 1000})
	c := newCampaign(t, app, map[string]any{"repeat_until": time.Now().Add(time.Hour)})
	if _, err := bm.Start(c.Id); err == nil {
		t.Fatal("repeat_until without repeat_days was accepted")
	}
}

func TestEnsureSchemaAddsNewFields(t *testing.T) {
	app, _ := newApp(t, Config{})
	col, err := app.FindCollectionByNameOrId(CampaignsId)
	if err != nil {
		t.Fatal(err)
	}
	col.Fields.RemoveById("bmc_repeat_days") // a collection made by an older version
	if err := app.Save(col); err != nil {
		t.Fatal(err)
	}
	if err := EnsureSchema(app); err != nil {
		t.Fatal(err)
	}
	col, _ = app.FindCollectionByNameOrId(CampaignsId)
	if f := col.Fields.GetById("bmc_repeat_days"); f == nil || f.Type() != core.FieldTypeNumber {
		t.Fatal("repeat_days wasn't added back")
	}
}
