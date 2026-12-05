package bulkmail

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// A template is a campaign with status template, written in the dashboard like any campaign (topic, subject, body,
// audience, rate) but never sent itself. Code fires it when something happens, usually from a record hook:
//
//	$bulkmail.trigger("speaker-added", { key: talk.id, vars: { name, title, url }, hold: "10m" })
//
// Each trigger copies the template into a new campaign (a run) with the vars merged in and schedules it. The key
// makes it once-only: a template sends once per key, so "the first time a talk is approved" is just the talk's id.

// TriggerInput is what [BulkMail.Trigger] fires a template with.
type TriggerInput struct {
	// Key makes the trigger once-only: a second trigger of the same template with the same key returns the first
	// run and sends nothing. Empty: every trigger sends.
	Key string
	// Vars are merged over the template's vars ({{name}} in its subject and body).
	Vars map[string]any
	// Hold delays the send, leaving time to cancel a mistake under Mail → Campaigns (default: none).
	Hold time.Duration
	// App, when set, is where the run is written: pass a transaction's app when triggering inside one.
	App core.App
}

// Trigger fires a template (by name or record id): it schedules a copy of it, Hold from now, and returns the copy.
func (bm *BulkMail) Trigger(template string, in TriggerInput) (*core.Record, error) {
	if bm.cfg.Daily == NoBulkMail {
		return nil, errNotAllowed
	}
	if in.Hold < 0 {
		return nil, errors.New("hold can't be negative")
	}
	app := in.App
	if app == nil {
		app = bm.app
	}
	tpl, err := findTemplate(app, template)
	if err != nil {
		return nil, err
	}
	if in.Key != "" {
		if run := findRun(app, tpl.Id, in.Key); run != nil {
			return run, nil
		}
	}
	if err := bm.validateCampaign(tpl); err != nil {
		return nil, fmt.Errorf("template %q: %w", tpl.GetString("name"), err)
	}

	vars := map[string]any{}
	if raw, err := json.Marshal(tpl.Get("vars")); err == nil {
		_ = json.Unmarshal(raw, &vars)
	}
	if vars == nil {
		vars = map[string]any{}
	}
	for k, v := range in.Vars {
		vars[k] = v
	}

	run := core.NewRecord(tpl.Collection())
	for _, f := range repeatFields {
		run.Set(f, tpl.Get(f))
	}
	name := tpl.GetString("name")
	if in.Key != "" {
		name += " · " + in.Key
	}
	if len(name) > 200 {
		name = name[:200]
	}
	run.Set("name", name)
	run.Set("vars", vars)
	run.Set("repeat_days", 0) // a run is one send; the template is what repeats
	run.Set("repeat_until", "")
	run.Set("template_of", tpl.Id)
	run.Set("trigger_key", in.Key)
	run.Set("status", StatusScheduled)
	run.Set("scheduled_at", bm.cfg.Now().UTC().Add(in.Hold))
	if err := app.Save(run); err != nil {
		// another trigger with the same key won the race: it's the run
		if in.Key != "" {
			if first := findRun(app, tpl.Id, in.Key); first != nil {
				return first, nil
			}
		}
		return nil, err
	}
	bm.poke()
	return run, nil
}

// findTemplate finds a template by record id, else by name (which must be unique among templates).
func findTemplate(app core.App, ref string) (*core.Record, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, errors.New("name the template to trigger")
	}
	if r, err := app.FindRecordById(CampaignsId, ref); err == nil && r.GetString("status") == StatusTemplate {
		return r, nil
	}
	found, err := app.FindRecordsByFilter(CampaignsId, "status = {:s} && name = {:n}", "", 2, 0,
		dbx.Params{"s": StatusTemplate, "n": ref})
	if err != nil {
		return nil, err
	}
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("no template named %q", ref)
	case 1:
		return found[0], nil
	}
	return nil, fmt.Errorf("more than one template is named %q: rename one, or trigger it by id", ref)
}

func findRun(app core.App, templateId, key string) *core.Record {
	r, err := app.FindFirstRecordByFilter(CampaignsId, "template_of = {:t} && trigger_key = {:k}",
		dbx.Params{"t": templateId, "k": key})
	if err != nil {
		return nil
	}
	return r
}

// parseHold reads a hold from JS or JSON: a Go duration string ("10m", "1h30m") or a number of seconds.
func parseHold(v any) (time.Duration, error) {
	switch x := v.(type) {
	case nil:
		return 0, nil
	case string:
		if strings.TrimSpace(x) == "" {
			return 0, nil
		}
		d, err := time.ParseDuration(strings.TrimSpace(x))
		if err != nil {
			return 0, fmt.Errorf("hold %q: use a duration such as \"10m\" or \"2h\"", x)
		}
		return d, nil
	case float64:
		return time.Duration(x * float64(time.Second)), nil
	case int:
		return time.Duration(x) * time.Second, nil
	case int64:
		return time.Duration(x) * time.Second, nil
	}
	return 0, fmt.Errorf("hold: use a duration such as \"10m\"")
}
