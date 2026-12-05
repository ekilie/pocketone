package contracts_test

import (
	"sort"
	"testing"

	"pocketone.dev/ext/extkit"

	_ "pocketone.dev/ext/contracts/api-tokens/verify/v1"
	_ "pocketone.dev/ext/contracts/billing/v1"
	_ "pocketone.dev/ext/contracts/bulkmail/v1"
	_ "pocketone.dev/ext/contracts/cache/clear/v1"
	_ "pocketone.dev/ext/contracts/instance/watch/v1"
	_ "pocketone.dev/ext/contracts/kv/v1"
	_ "pocketone.dev/ext/contracts/llm/align/v1"
	_ "pocketone.dev/ext/contracts/llm/chat/v1"
	_ "pocketone.dev/ext/contracts/llm/embed/v1"
	_ "pocketone.dev/ext/contracts/llm/image/v1"
	_ "pocketone.dev/ext/contracts/llm/ledger/v1"
	_ "pocketone.dev/ext/contracts/llm/music/v1"
	_ "pocketone.dev/ext/contracts/llm/search/v1"
	_ "pocketone.dev/ext/contracts/llm/speech/v1"
	_ "pocketone.dev/ext/contracts/llm/text/v1"
	_ "pocketone.dev/ext/contracts/llm/transcribe/v1"
	_ "pocketone.dev/ext/contracts/llm/video/v1"
	_ "pocketone.dev/ext/contracts/mail/feedback/ses/v1"
	_ "pocketone.dev/ext/contracts/mail/suppression/v1"
	_ "pocketone.dev/ext/contracts/remote/v1"
	_ "pocketone.dev/ext/contracts/restore/v1"
	_ "pocketone.dev/ext/contracts/settings/v1"
	_ "pocketone.dev/ext/contracts/vacuum/v1"
)

// anyoneOps are the only operations that take no credential, and why each is safe that way. An anyone op skips the
// token's scopes: over MCP its handler sees the caller as they are, so a superuser token scoped to anything else would
// pass any a.Superuser() check inside. An op whose handler needs a caller is signed-in, never anyone. Adding one here
// means saying why it's safe for a stranger, or a token scoped to something else, to call it.
var anyoneOps = map[string]string{
	"billing/v1 checkout":                  "pay-first checkout works signed out; signed in, it only buys for the caller",
	"billing/v1 pay":                       "the processor's checkout page, by checkout id",
	"billing/v1 webhook":                   "the processor calls it; the handler verifies its signature",
	"mail.feedback.ses/v1 sns":             "AWS SNS calls it; the handler verifies the SNS signature and topic",
	"mail.suppression/v1 unsubscribe_page": "the page an email's unsubscribe link opens; the handler checks the signed token and never unsubscribes on GET",
	"mail.suppression/v1 unsubscribe":      "confirms that page, or a provider's one-click POST; the handler checks the signed token",
	"remote/v1 whoami":                     "discovery: the app's public name and contracts, and only the caller's own identity",
}

func TestAnyoneOpsAreJustified(t *testing.T) {
	seen := map[string]bool{}
	for _, w := range extkit.Wires() {
		for _, op := range w.Ops {
			if op.Access != extkit.AccessAnyone {
				continue
			}
			key := string(w.ID) + " " + op.Name
			seen[key] = true
			if _, ok := anyoneOps[key]; !ok {
				t.Errorf("%s is access=anyone: make it signed-in, or add it to anyoneOps with why it's safe", key)
			}
		}
	}
	var stale []string
	for k := range anyoneOps {
		if !seen[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	for _, k := range stale {
		t.Errorf("anyoneOps lists %s, which isn't access=anyone (or isn't linked here)", k)
	}
}
