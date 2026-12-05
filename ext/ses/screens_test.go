package ses

import (
	"net/http"
	"strings"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"pocketone.dev/ext/extkit"
	"pocketone.dev/ext/settings"
)

// The checklist's unpublished routes: superusers only, errors as extkit errors, and not a contract's.
func TestChecklistRoutes(t *testing.T) {
	factory := func(t testing.TB) *tests.TestApp {
		app, err := tests.NewTestApp()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := extkit.Setup(app, []extkit.Extension{settings.New(), New(Config{})}, nil, nil); err != nil {
			t.Fatal(err)
		}
		return app
	}
	token := func() string {
		app := factory(t)
		defer app.Cleanup()
		su, err := app.FindAuthRecordByEmail(core.CollectionNameSuperusers, "test@example.com")
		if err != nil {
			t.Fatal(err)
		}
		tok, err := su.NewAuthToken()
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}()
	auth := map[string]string{"Authorization": token}
	for _, sc := range []tests.ApiScenario{
		{Name: "setup", Method: http.MethodGet, URL: "/api/_ext/ses/setup", Headers: auth, ExpectedStatus: 200,
			ExpectedContent: []string{`"id":"identity"`, `"endpoint":`}, TestAppFactory: factory},
		{Name: "setup as guest", Method: http.MethodGet, URL: "/api/_ext/ses/setup", ExpectedStatus: 401,
			ExpectedContent: []string{`"data":{}`}, TestAppFactory: factory},
		{Name: "tick", Method: http.MethodPost, URL: "/api/_ext/ses/tick", Headers: auth,
			Body: strings.NewReader(`{"step":"identity","done":true}`), ExpectedStatus: 200,
			ExpectedContent: []string{`"detail":"Ticked `}, TestAppFactory: factory},
		{Name: "tick an automatic step", Method: http.MethodPost, URL: "/api/_ext/ses/tick", Headers: auth,
			Body: strings.NewReader(`{"step":"smtp","done":true}`), ExpectedStatus: 400,
			ExpectedContent: []string{`"code":"bad_request"`, `isn't a step you tick`}, TestAppFactory: factory},
		{Name: "test without SES", Method: http.MethodPost, URL: "/api/_ext/ses/test", Headers: auth, ExpectedStatus: 400,
			ExpectedContent: []string{`doesn't send through SES yet`}, TestAppFactory: factory},
		{Name: "gone from the contract", Method: http.MethodGet, URL: "/api/_c/mail.feedback.ses/v1/setup", Headers: auth,
			ExpectedStatus: 404, ExpectedContent: []string{`"data":{}`}, TestAppFactory: factory},
	} {
		sc.Test(t)
	}
}
