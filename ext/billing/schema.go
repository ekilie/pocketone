package billing

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"pocketone.dev/ext/extkit"
)

// The collections, named `_billing_<table>`. Ids never change.
const (
	ProductsCollection  = "_billing_products"
	ItemsCollection     = "_billing_items"
	EventsCollection    = "_billing_events"
	CheckoutsCollection = "_billing_checkouts"

	ProductsID  = "pbc_billing_products"
	ItemsID     = "pbc_billing_items"
	EventsID    = "pbc_billing_events"
	CheckoutsID = "pbc_billing_checkouts"
)

// Migrations implements extkit.Migrator: 0001 creates products, items, events and checkouts.
func (*Extension) Migrations() []extkit.Migration {
	return []extkit.Migration{{Name: "0001_billing", Up: createBilling, Down: dropBilling}}
}

// ownItems lets an auth record list and view its own items through the records API.
const ownItems = `@request.auth.id != "" && owner = @request.auth.id && owner_collection = @request.auth.collectionId`

// activeProducts lets anyone list the products for sale (a pricing page).
const activeProducts = `active = true`

func timestamps(prefix string) []core.Field {
	return []core.Field{
		&core.AutodateField{Id: prefix + "_created", Name: "created", OnCreate: true, System: true},
		&core.AutodateField{Id: prefix + "_updated", Name: "updated", OnCreate: true, OnUpdate: true, System: true},
	}
}

func createBilling(tx core.App) error {
	products := core.NewBaseCollection(ProductsCollection, ProductsID)
	products.System = true
	pr := activeProducts
	products.ListRule, products.ViewRule = &pr, &pr
	products.Fields.Add(
		&core.TextField{Id: "bp_key", Name: "key", Required: true, Max: 100, Pattern: `^[a-z0-9][a-z0-9_.-]*$`,
			Help: "What your code calls it: checkout {\"product\": \"pro\"}."},
		&core.TextField{Id: "bp_name", Name: "name", Max: 200},
		&core.TextField{Id: "bp_description", Name: "description", Max: 2000},
		&core.SelectField{Id: "bp_kind", Name: "kind", Required: true, MaxSelect: 1, Values: []string{"subscription", "order"},
			Help: "subscription: renews; order: paid once."},
		&core.JSONField{Id: "bp_prices", Name: "prices", MaxSize: 1 << 12,
			Help: `The price at each processor: {"stripe": "price_...", "paddle": "pri_...", "creem": "prod_..."}.`},
		&core.JSONField{Id: "bp_grants", Name: "grants", MaxSize: 1 << 12,
			Help: `What one unit grants while it's active: {"instances": 1}.`},
		&core.BoolField{Id: "bp_active", Name: "active", Help: "On sale. Items bought earlier keep their grants either way."},
		&core.NumberField{Id: "bp_sort", Name: "sort", OnlyInt: true},
	)
	products.Fields.Add(timestamps("bp")...)
	products.AddIndex("idx__billing_products_key", true, "key", "")
	if err := tx.Save(products); err != nil {
		return err
	}

	items := core.NewBaseCollection(ItemsCollection, ItemsID)
	items.System = true
	own := ownItems
	items.ListRule, items.ViewRule = &own, &own
	items.Fields.Add(
		&core.TextField{Id: "bi_owner_collection", Name: "owner_collection", Required: true, Max: 100, Help: "Id of the owner's auth collection."},
		&core.TextField{Id: "bi_owner", Name: "owner", Required: true, Max: 100, Help: "Id of the owner record."},
		&core.TextField{Id: "bi_processor", Name: "processor", Max: 50, Help: "The payment processor (payments/v1 key); empty for a manual grant."},
		&core.SelectField{Id: "bi_kind", Name: "kind", Required: true, MaxSelect: 1, Values: []string{"subscription", "order", "manual"}},
		&core.TextField{Id: "bi_external_id", Name: "external_id", Max: 200, Help: "The subscription or order id at the processor."},
		&core.TextField{Id: "bi_customer", Name: "customer", Max: 200, Help: "The customer id at the processor."},
		&core.TextField{Id: "bi_email", Name: "email", Max: 320, Help: "The email the processor has."},
		&core.TextField{Id: "bi_product", Name: "product", Required: true, Max: 100, Help: "A product key."},
		&core.TextField{Id: "bi_price", Name: "price", Max: 200, Help: "The processor's price id it was bought at."},
		&core.NumberField{Id: "bi_quantity", Name: "quantity", OnlyInt: true},
		&core.TextField{Id: "bi_status", Name: "status", Required: true, Max: 50},
		&core.DateField{Id: "bi_renews_at", Name: "renews_at"},
		&core.DateField{Id: "bi_ends_at", Name: "ends_at"},
		&core.TextField{Id: "bi_note", Name: "note", Max: 2000},
		&core.JSONField{Id: "bi_data", Name: "data", MaxSize: 1 << 18, Hidden: true, Help: "The processor's own object, for support."},
	)
	items.Fields.Add(timestamps("bi")...)
	items.AddIndex("idx__billing_items_external", true, "processor, kind, external_id", "external_id != ''")
	items.AddIndex("idx__billing_items_owner", false, "owner_collection, owner", "")
	if err := tx.Save(items); err != nil {
		return err
	}

	events := core.NewBaseCollection(EventsCollection, EventsID)
	events.System = true
	events.Fields.Add(
		&core.TextField{Id: "be_processor", Name: "processor", Max: 50},
		&core.TextField{Id: "be_event_id", Name: "event_id", Max: 200},
		&core.TextField{Id: "be_type", Name: "type", Max: 200, Help: "The processor's own event type."},
		&core.TextField{Id: "be_kind", Name: "kind", Max: 50, Help: "The normalized kind (payments/v1)."},
		&core.TextField{Id: "be_about", Name: "about", Max: 250, Help: "kind:id of what it's about."},
		&core.TextField{Id: "be_item", Name: "item", Max: 100},
		&core.TextField{Id: "be_result", Name: "result", Max: 2000, Help: "What it changed, or why nothing."},
		&core.TextField{Id: "be_error", Name: "error", Max: 2000},
		&core.AutodateField{Id: "be_created", Name: "created", OnCreate: true, System: true},
	)
	events.AddIndex("idx__billing_events_created", false, "created", "")
	if err := tx.Save(events); err != nil {
		return err
	}

	checkouts := core.NewBaseCollection(CheckoutsCollection, CheckoutsID)
	checkouts.System = true
	checkouts.Fields.Add(
		&core.TextField{Id: "bc_product", Name: "product", Required: true, Max: 100},
		&core.NumberField{Id: "bc_quantity", Name: "quantity", OnlyInt: true},
		&core.TextField{Id: "bc_processor", Name: "processor", Max: 50},
		&core.TextField{Id: "bc_external_id", Name: "external_id", Max: 200, Help: "The processor's checkout id."},
		&core.TextField{Id: "bc_owner_collection", Name: "owner_collection", Max: 100},
		&core.TextField{Id: "bc_owner", Name: "owner", Max: 100, Help: "Empty for a signed-out (pay-first) checkout until it completes."},
		&core.TextField{Id: "bc_email", Name: "email", Max: 320},
		&core.TextField{Id: "bc_claim_hash", Name: "claim_hash", Max: 100, Hidden: true, Help: "sha256 of the browser's claim token."},
		&core.TextField{Id: "bc_page", Name: "page", Max: 1 << 16, Hidden: true, Help: "The checkout page, for processors that need one."},
		&core.SelectField{Id: "bc_status", Name: "status", MaxSelect: 1, Values: []string{"open", "completed"}},
		&core.TextField{Id: "bc_item", Name: "item", Max: 100},
	)
	checkouts.Fields.Add(timestamps("bc")...)
	checkouts.AddIndex("idx__billing_checkouts_external", false, "processor, external_id", "")
	return tx.Save(checkouts)
}

func dropBilling(tx core.App) error {
	for _, name := range []string{CheckoutsCollection, EventsCollection, ItemsCollection, ProductsCollection} {
		c, err := tx.FindCollectionByNameOrId(name)
		if err != nil {
			continue
		}
		c.System = false // a system collection can't be deleted
		if err := tx.SaveNoValidate(c); err != nil {
			return err
		}
		if err := tx.Delete(c); err != nil {
			return err
		}
	}
	return nil
}
