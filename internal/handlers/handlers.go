// Package handlers connects HTTP routes to the refinery service.
package handlers

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/edible-oil-refinery-tracker/internal/domain"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/auth"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/fault"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/web"
)

type handler struct{ svc *domain.Service }

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	h := &handler{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, h.dashboard)

	app.Page("GET /deliveries", auth.Viewer, h.deliveryList)
	app.Page("GET /deliveries.csv", auth.Viewer, h.deliveryCSV)
	app.Page("GET /deliveries/new", auth.Operator, h.deliveryNew)
	app.Page("POST /deliveries/new", auth.Operator, h.deliveryArrive)
	app.Page("GET /deliveries/{id}", auth.Viewer, h.deliveryShow)
	app.Page("POST /deliveries/{id}/full", auth.Operator, h.deliveryFull)
	app.Page("POST /deliveries/{id}/test", auth.Operator, h.deliveryTest)
	app.Page("POST /deliveries/{id}/accept", auth.Operator, h.deliveryAccept)
	app.Page("POST /deliveries/{id}/empty", auth.Operator, h.deliveryEmpty)
	app.Page("POST /deliveries/{id}/reject", auth.Operator, h.deliveryReject)
	app.Page("POST /deliveries/{id}/correct", auth.Supervisor, h.deliveryCorrect)
	app.Page("GET /import", auth.Operator, h.importForm)
	app.Page("POST /import", auth.Operator, h.importRun)

	app.Page("GET /tanks", auth.Viewer, h.tankList)
	app.Page("GET /tanks/new", auth.Supervisor, h.tankNew)
	app.Page("POST /tanks/new", auth.Supervisor, h.tankSave)
	app.Page("GET /tanks/{id}", auth.Viewer, h.tankShow)
	app.Page("GET /tanks/{id}/edit", auth.Supervisor, h.tankEdit)
	app.Page("POST /tanks/{id}/edit", auth.Supervisor, h.tankSave)
	app.Page("POST /tanks/{id}/count", auth.Operator, h.tankCount)
	app.Page("POST /tanks/{id}/ship", auth.Operator, h.tankShip)
	app.Page("POST /counts/{id}/post", auth.Supervisor, h.countPost)
	app.Page("POST /counts/{id}/drop", auth.Supervisor, h.countDrop)

	app.Page("GET /batches", auth.Viewer, h.batchList)
	app.Page("GET /batches.csv", auth.Viewer, h.batchCSV)
	app.Page("GET /batches/new", auth.Operator, h.batchNew)
	app.Page("POST /batches/new", auth.Operator, h.batchStart)
	app.Page("GET /batches/{id}", auth.Viewer, h.batchShow)
	app.Page("POST /batches/{id}/stage", auth.Operator, h.batchStage)
	app.Page("POST /batches/{id}/undo", auth.Operator, h.batchUndo)
	app.Page("POST /batches/{id}/test", auth.Operator, h.batchTest)
	app.Page("POST /batches/{id}/explain", auth.Operator, h.batchExplain)
	app.Page("POST /batches/{id}/release", auth.Supervisor, h.batchRelease)
	app.Page("POST /batches/{id}/repeat", auth.Supervisor, h.batchRepeat)
	app.Page("POST /batches/{id}/recycle", auth.Supervisor, h.batchRecycle)
	app.Page("POST /batches/{id}/cancel", auth.Operator, h.batchCancel)

	app.Page("GET /runs", auth.Viewer, h.runList)
	app.Page("GET /runs.csv", auth.Viewer, h.runCSV)
	app.Page("GET /runs/new", auth.Operator, h.runNew)
	app.Page("POST /runs/new", auth.Operator, h.runStart)
	app.Page("GET /runs/{id}", auth.Viewer, h.runShow)
	app.Page("POST /runs/{id}/checks", auth.Operator, h.runCheck)
	app.Page("POST /runs/{id}/finish", auth.Operator, h.runFinish)
	app.Page("POST /runs/{id}/cancel", auth.Operator, h.runCancel)

	app.Page("GET /losses", auth.Viewer, h.losses)
	app.Page("GET /losses.csv", auth.Viewer, h.lossesCSV)
	app.Page("GET /balance", auth.Viewer, h.balance)
	app.Page("GET /balance.csv", auth.Viewer, h.balanceCSV)

	app.Page("GET /oils", auth.Viewer, h.oilList)
	app.Page("GET /oils/new", auth.Supervisor, h.oilNew)
	app.Page("POST /oils/new", auth.Supervisor, h.oilSave)
	app.Page("GET /oils/{id}/edit", auth.Supervisor, h.oilEdit)
	app.Page("POST /oils/{id}/edit", auth.Supervisor, h.oilSave)
	app.Page("GET /suppliers", auth.Viewer, h.supplierList)
	app.Page("GET /suppliers/new", auth.Supervisor, h.supplierNew)
	app.Page("POST /suppliers/new", auth.Supervisor, h.supplierSave)
	app.Page("GET /suppliers/{id}/edit", auth.Supervisor, h.supplierEdit)
	app.Page("POST /suppliers/{id}/edit", auth.Supervisor, h.supplierSave)
	app.Page("GET /packs", auth.Viewer, h.packList)
	app.Page("GET /packs/new", auth.Supervisor, h.packNew)
	app.Page("POST /packs/new", auth.Supervisor, h.packSave)
	app.Page("GET /packs/{id}/edit", auth.Supervisor, h.packEdit)
	app.Page("POST /packs/{id}/edit", auth.Supervisor, h.packSave)
	app.Page("GET /routes", auth.Viewer, h.routeList)
	app.Page("GET /routes/new", auth.Supervisor, h.routeNew)
	app.Page("POST /routes/new", auth.Supervisor, h.routeSave)
	app.Page("GET /routes/{id}", auth.Viewer, h.routeShow)
	app.Page("GET /routes/{id}/edit", auth.Supervisor, h.routeEdit)
	app.Page("POST /routes/{id}/edit", auth.Supervisor, h.routeSave)
	app.Page("GET /routes/{id}/stages/new", auth.Supervisor, h.stageNew)
	app.Page("POST /routes/{id}/stages/new", auth.Supervisor, h.stageAdd)
	app.Page("GET /stages/{id}/edit", auth.Supervisor, h.stageEdit)
	app.Page("POST /stages/{id}/edit", auth.Supervisor, h.stageSave)
	app.Page("POST /stages/{id}/delete", auth.Supervisor, h.stageRemove)
	app.Page("GET /settings", auth.Supervisor, h.settings)
	app.Page("POST /settings", auth.Supervisor, h.settingsSave)

	h.registerAPI(app)
}

func path(format string, args ...any) string { return fmt.Sprintf(format, args...) }

// round and dec give figures with two decimals for JSON and CSV.
func round(v float64) float64 {
	x, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', 2, 64), 64)
	return x
}

func dec(v float64) string { return web.FormatFloat(round(v)) }

// formFault turns the errors of a small form into one message.
func formFault(f *web.Form) error {
	msgs := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		msgs = append(msgs, m)
	}
	sort.Strings(msgs)
	return fault.Invalid("", "%s", strings.Join(msgs, " "))
}

// act reads a small form on a record page, runs one change and returns to
// the page with a message.
func act(c *web.Ctx, back, done string, do func(id int64, f *web.Form) error) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	if err := do(id, c.Form()); err != nil {
		return err
	}
	return c.Redirect(path(back, id), "ok", done)
}

// finish completes a form page: it saves when the form is valid, and shows
// the form again with its errors otherwise.
func finish(c *web.Ctx, f *web.Form, page, title string, data any, done string, save func() (string, error)) error {
	if f.OK() {
		to, err := save()
		if err == nil {
			return c.Redirect(to, "ok", done)
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid(page, title, data)
}

// reason reads the text that explains a decision.
func reason(f *web.Form, required bool) (string, error) {
	r := f.Text("reason", "Reason", 300, required)
	if !f.OK() {
		return "", formFault(f)
	}
	return r, nil
}

func options[T any](list []T, err error, label func(T) (int64, string)) ([]web.Option, error) {
	out := make([]web.Option, 0, len(list))
	for _, x := range list {
		id, text := label(x)
		out = append(out, web.Option{Value: web.IDString(id), Label: text})
	}
	return out, err
}

func (h *handler) oilOptions(active bool) ([]web.Option, error) {
	l, err := h.svc.Oils(active)
	return options(l, err, func(o domain.Oil) (int64, string) { return o.ID, o.Label() })
}

func (h *handler) supplierOptions(active bool) ([]web.Option, error) {
	l, err := h.svc.Suppliers(active)
	return options(l, err, func(x domain.Supplier) (int64, string) { return x.ID, x.Label() })
}

// tankOptions lists tanks of a kind. oil 0 means every oil.
func (h *handler) tankOptions(kind string, oil int64, withStock bool) ([]web.Option, error) {
	l, err := h.svc.Tanks(kind, true)
	kept := l[:0]
	for _, t := range l {
		if (oil == 0 || t.Tank.OilID == oil) && (!withStock || t.Stock.Kg > 0) {
			kept = append(kept, t)
		}
	}
	return options(kept, err, func(t domain.TankView) (int64, string) {
		text := t.Tank.Label()
		if t.Oil.Code != "" {
			text += ", " + t.Oil.Code
		}
		if withStock {
			return t.Tank.ID, fmt.Sprintf("%s (%s kg inside)", text, dec(t.Stock.Kg))
		}
		return t.Tank.ID, fmt.Sprintf("%s (%s kg free)", text, dec(t.Free()))
	})
}

// filterForm holds the choices shared by lists and reports.
type filterForm struct {
	F         *web.Form
	Oils      []web.Option
	Suppliers []web.Option
	States    []web.Option
	Currency  string
	Export    string
}

// readFilter reads oil, supplier, state, search and period. days is the
// default length of the period; zero leaves it open.
func (h *handler) readFilter(c *web.Ctx, days int, export string, states []web.Option) (domain.Filter, filterForm, error) {
	d := filterForm{States: states}
	var flt domain.Filter
	var err error
	if d.Oils, err = h.oilOptions(false); err != nil {
		return flt, d, err
	}
	if d.Suppliers, err = h.supplierOptions(false); err != nil {
		return flt, d, err
	}
	set, err := h.svc.Settings()
	if err != nil {
		return flt, d, err
	}
	d.Currency = set.Currency
	f := web.NewForm(nil)
	for _, k := range []string{"oil", "supplier", "state", "q", "from", "to"} {
		f.Values.Set(k, c.Query(k))
	}
	if days > 0 && f.Get("from") == "" {
		f.Values.Set("from", web.FormatDate(time.Now().AddDate(0, 0, 1-days)))
	}
	d.F = f
	flt = domain.Filter{OilID: f.ID("oil", "Oil", false), SupplierID: f.ID("supplier", "Supplier", false), State: f.Choice("state", "State", states, false),
		Search: f.Text("q", "Search", 80, false), From: f.Date("from", "From", false), To: f.Date("to", "To", false)}
	if !flt.To.IsZero() {
		if flt.To.Before(flt.From) {
			f.Fail("to", "The end date is before the start date.")
		}
		flt.To = flt.To.AddDate(0, 0, 1)
	}
	q := url.Values{}
	for k := range f.Values {
		if v := f.Get(k); v != "" {
			q.Set(k, v)
		}
	}
	d.Export = export + "?" + q.Encode()
	return flt, d, nil
}

func (h *handler) dashboard(c *web.Ctx) error {
	set, err := h.svc.Settings()
	if err != nil {
		return err
	}
	y, m, day := time.Now().Date()
	o, err := h.svc.Today(domain.Filter{From: time.Date(y, m, day-29, 0, 0, 0, 0, time.Local)})
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Plant today", struct {
		domain.Overview
		Currency string
	}{o, set.Currency})
}
