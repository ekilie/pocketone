package bulkmail

import (
	"errors"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// repeatFields are the campaign fields a run copies into the next one: its content, audience and settings.
var repeatFields = []string{
	"name", "subject", "html", "text", "from_name", "from_address", "audience", "vars", "rate_per_sec", "test_to",
	"repeat_days", "repeat_until", "transactional", "topic",
}

func validateRepeat(c *core.Record) error {
	if c.GetInt("repeat_days") < 0 {
		return errors.New("repeat every can't be negative")
	}
	if c.GetInt("repeat_days") == 0 && !c.GetDateTime("repeat_until").IsZero() {
		return errors.New("set how often it repeats, or clear repeat until")
	}
	return nil
}

// nextRunAt is when the run after c goes out: repeat_days after c's scheduled time (or after now, for a campaign
// sent right away), moved past now in whole steps. ok is false when c doesn't repeat or the next run would come
// after repeat_until.
func nextRunAt(c *core.Record, now time.Time) (at time.Time, ok bool) {
	days := c.GetInt("repeat_days")
	if days <= 0 {
		return time.Time{}, false
	}
	step := time.Duration(days) * 24 * time.Hour
	base := now
	if s := c.GetDateTime("scheduled_at"); !s.IsZero() {
		base = s.Time()
	}
	at = base.Add(step)
	for !at.After(now) { // a run that started late (paused, or the app was down) keeps the series' time of day
		at = at.Add(step)
	}
	if until := c.GetDateTime("repeat_until"); !until.IsZero() && at.After(until.Time()) {
		return time.Time{}, false
	}
	return at.UTC(), true
}

// scheduleNextRun creates the next run of a repeating campaign that just started: a copy of it, scheduled
// repeat_days later, with its own ledger (so its audience is resolved again when it starts and everyone who still
// matches gets it). It runs once per campaign: repeat_next records the run it made. Canceling or deleting a
// scheduled run ends the series.
func (bm *BulkMail) scheduleNextRun(c *core.Record) error {
	if c.GetString("repeat_next") != "" {
		return nil
	}
	at, ok := nextRunAt(c, bm.cfg.Now().UTC())
	if !ok {
		return nil
	}
	next := core.NewRecord(c.Collection())
	for _, f := range repeatFields {
		next.Set(f, c.Get(f))
	}
	next.Set("status", StatusScheduled)
	next.Set("scheduled_at", at)
	return bm.app.RunInTransaction(func(tx core.App) error {
		if err := tx.Save(next); err != nil {
			return err
		}
		c.Set("repeat_next", next.Id)
		return tx.Save(c)
	})
}
