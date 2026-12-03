package billingv1

import (
	"embed"
	"io/fs"
)

//go:embed ui
var uiFiles embed.FS

// The Billing page works for every provider: actions call this contract, lists read the provider's collections, and
// settings are settings/v1 sections in the "billing" group.
var _ = func() bool {
	sub, _ := fs.Sub(uiFiles, "ui")
	Contract.UI("billing", sub)
	return true
}()
