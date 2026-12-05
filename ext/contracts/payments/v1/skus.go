package paymentsv1

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// SKUTable keeps a processor's SKU prices in a collection of its own: one row per price, with the SKU it sells and
// whether new checkouts use it. A provider embeds it for PriceFor, SKUFor, SKUs and SetSKU, and creates the collection
// with [CreateSKUTable] in its migration.
//
//	type Stripe struct{ paymentsv1.SKUTable; ... }
//	s := &Stripe{SKUTable: paymentsv1.SKUTable{App: app, Spec: skuSpec}}
type SKUTable struct {
	App  core.App
	Spec SKUTableSpec
}

// SKUTableSpec describes a processor's SKU collection.
type SKUTableSpec struct {
	Processor  string // the payments/v1 key ("stripe")
	Collection string // "_stripe_skus"
	ID         string // the collection's id, which never changes ("pbc_stripe_skus")
	PriceField string // the processor's own word for its id: "price_id" (Stripe, Paddle), "product_id" (Creem)
	PriceHelp  string // shown under the field: "The Stripe price id (price_...)."
}

func (t SKUTable) find(filter string, params dbx.Params) (*core.Record, error) {
	r, err := t.App.FindFirstRecordByFilter(t.Spec.Collection, filter, params)
	if err != nil {
		if isNoRows(err) {
			return nil, ErrNotSold
		}
		return nil, err
	}
	return r, nil
}

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }

// PriceFor implements Processor.PriceFor.
func (t SKUTable) PriceFor(_ context.Context, in SKURef) (PriceRef, error) {
	r, err := t.find("sku = {:s} && sells = true", dbx.Params{"s": in.SKU})
	if err != nil {
		return PriceRef{}, err
	}
	return PriceRef{Price: r.GetString(t.Spec.PriceField)}, nil
}

// SKUFor implements Processor.SKUFor.
func (t SKUTable) SKUFor(_ context.Context, in PriceRef) (SKURef, error) {
	if in.Price == "" {
		return SKURef{}, ErrNotSold
	}
	r, err := t.find(t.Spec.PriceField+" = {:p}", dbx.Params{"p": in.Price})
	if err != nil {
		return SKURef{}, err
	}
	return SKURef{SKU: r.GetString("sku")}, nil
}

// SKUs implements Processor.SKUs.
func (t SKUTable) SKUs(context.Context) (SKUList, error) {
	recs, err := t.App.FindRecordsByFilter(t.Spec.Collection, "", "sku,-sells", 0, 0)
	if err != nil {
		return SKUList{}, err
	}
	out := SKUList{Items: make([]SKUPrice, 0, len(recs)), Collection: t.Spec.Collection}
	for _, r := range recs {
		out.Items = append(out.Items, t.of(r))
	}
	return out, nil
}

func (t SKUTable) of(r *core.Record) SKUPrice {
	return SKUPrice{SKU: r.GetString("sku"), Price: r.GetString(t.Spec.PriceField), Sells: r.GetBool("sells")}
}

// SetSKU implements Processor.SetSKU.
func (t SKUTable) SetSKU(_ context.Context, in SKUPrice) (SKUPrice, error) {
	if in.SKU == "" || in.Price == "" {
		return SKUPrice{}, errors.New("payments: a SKU price needs a sku and a price")
	}
	var out SKUPrice
	err := t.App.RunInTransaction(func(tx core.App) error {
		var err error
		out, err = setSKU(tx, t.Spec, in)
		return err
	})
	return out, err
}

func setSKU(tx core.App, spec SKUTableSpec, in SKUPrice) (SKUPrice, error) {
	col, err := tx.FindCachedCollectionByNameOrId(spec.Collection)
	if err != nil {
		return SKUPrice{}, err
	}
	if in.Sells {
		// the SKU's other prices stop taking new checkouts
		others, err := tx.FindRecordsByFilter(col, "sku = {:s} && sells = true && "+spec.PriceField+" != {:p}", "", 0, 0,
			dbx.Params{"s": in.SKU, "p": in.Price})
		if err != nil {
			return SKUPrice{}, err
		}
		for _, o := range others {
			o.Set("sells", false)
			if err := tx.Save(o); err != nil {
				return SKUPrice{}, err
			}
		}
	}
	r, err := tx.FindFirstRecordByData(col, spec.PriceField, in.Price)
	if err != nil {
		if !isNoRows(err) {
			return SKUPrice{}, err
		}
		r = core.NewRecord(col)
		r.Set(spec.PriceField, in.Price)
	}
	r.Set("sku", in.SKU)
	r.Set("sells", in.Sells)
	if err := tx.Save(r); err != nil {
		return SKUPrice{}, err
	}
	return SKUTable{Spec: spec}.of(r), nil
}

// CreateSKUTable is a processor's migration: it creates the SKU collection (superusers only). On an app that still
// has billing's old `_billing_products.prices` field (before billing's 0002 migration), it copies this processor's
// entries in, each one selling its SKU; billing then drops the field.
func CreateSKUTable(tx core.App, spec SKUTableSpec) error {
	col := core.NewBaseCollection(spec.Collection, spec.ID)
	col.System = true
	col.Fields.Add(
		&core.TextField{Id: spec.ID + "_sku", Name: "sku", Required: true, Max: 100, Pattern: `^[a-z0-9][a-z0-9_.-]*$`,
			Help: "The SKU this price sells: a key in _billing_skus."},
		&core.TextField{Id: spec.ID + "_price", Name: spec.PriceField, Required: true, Max: 200, Help: spec.PriceHelp},
		&core.BoolField{Id: spec.ID + "_sells", Name: "sells",
			Help: "New checkouts of the SKU use this price (one per SKU). Off: it still maps its renewals back to the SKU."},
		&core.AutodateField{Id: spec.ID + "_created", Name: "created", OnCreate: true, System: true},
		&core.AutodateField{Id: spec.ID + "_updated", Name: "updated", OnCreate: true, OnUpdate: true, System: true},
	)
	col.AddIndex("idx_"+spec.Collection+"_price", true, spec.PriceField, "")
	col.AddIndex("idx_"+spec.Collection+"_sells", true, "sku", "sells = 1")
	if err := tx.Save(col); err != nil {
		return err
	}
	return importLegacyPrices(tx, spec)
}

// importLegacyPrices copies this processor's ids out of `_billing_products.prices`, billing's field before its SKU
// tables moved to the processors (2026-12). Remove once no app predates billing's 0002 migration.
func importLegacyPrices(tx core.App, spec SKUTableSpec) error {
	products, err := tx.FindCollectionByNameOrId("_billing_products")
	if err != nil || products.Fields.GetByName("prices") == nil {
		return nil
	}
	recs, err := tx.FindAllRecords(products)
	if err != nil {
		return err
	}
	for _, r := range recs {
		var prices map[string]string
		if raw := r.GetString("prices"); raw != "" {
			if err := json.Unmarshal([]byte(raw), &prices); err != nil {
				return err
			}
		}
		if prices[spec.Processor] == "" {
			continue
		}
		if _, err := setSKU(tx, spec, SKUPrice{SKU: r.GetString("key"), Price: prices[spec.Processor], Sells: true}); err != nil {
			return err
		}
	}
	return nil
}

// DropSKUTable undoes [CreateSKUTable].
func DropSKUTable(tx core.App, spec SKUTableSpec) error {
	c, err := tx.FindCollectionByNameOrId(spec.Collection)
	if err != nil {
		return nil
	}
	c.System = false // a system collection can't be deleted
	if err := tx.SaveNoValidate(c); err != nil {
		return err
	}
	return tx.Delete(c)
}

// SKUMap keeps SKU prices in memory, for tests and demo processors that have no collection. The zero value is
// ready to use.
type SKUMap struct {
	mu    sync.Mutex
	items []SKUPrice
}

// PriceFor implements Processor.PriceFor.
func (m *SKUMap) PriceFor(_ context.Context, in SKURef) (PriceRef, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, it := range m.items {
		if it.SKU == in.SKU && it.Sells {
			return PriceRef{Price: it.Price}, nil
		}
	}
	return PriceRef{}, ErrNotSold
}

// SKUFor implements Processor.SKUFor.
func (m *SKUMap) SKUFor(_ context.Context, in PriceRef) (SKURef, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, it := range m.items {
		if it.Price == in.Price {
			return SKURef{SKU: it.SKU}, nil
		}
	}
	return SKURef{}, ErrNotSold
}

// SKUs implements Processor.SKUs.
func (m *SKUMap) SKUs(context.Context) (SKUList, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return SKUList{Items: slices.Clone(m.items)}, nil
}

// SetSKU implements Processor.SetSKU.
func (m *SKUMap) SetSKU(_ context.Context, in SKUPrice) (SKUPrice, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	found := false
	for i := range m.items {
		if m.items[i].Price == in.Price {
			m.items[i], found = in, true
		} else if in.Sells && m.items[i].SKU == in.SKU {
			m.items[i].Sells = false
		}
	}
	if !found {
		m.items = append(m.items, in)
	}
	return in, nil
}
