package handlers

import (
	"strings"

	"zenvosoft.com/edible-oil-refinery-tracker/internal/domain"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/store"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/web"
)

// masterForm is the add or edit page of a master record.
type masterForm struct {
	F    *web.Form
	New  bool
	Back string
}

func newMaster(back string, values map[string]string) masterForm {
	return masterForm{web.NewForm(values), true, back}
}

func oldMaster(back string, values map[string]string) masterForm {
	return masterForm{web.NewForm(values), false, back}
}

// savedMaster reads the posted form. The ID is 0 on an add page.
func savedMaster(c *web.Ctx, back string) (masterForm, int64, error) {
	m := masterForm{c.Form(), c.R.PathValue("id") == "", back}
	if m.New {
		return m, 0, nil
	}
	id, err := c.PathID()
	return m, id, err
}

// active is true for a new record, and the check box otherwise.
func (m masterForm) active() bool { return m.New || m.F.Bool("active") }

func (h *handler) oilList(c *web.Ctx) error {
	l, err := h.svc.Oils(false)
	if err != nil {
		return err
	}
	return c.Render("oils", "Oils", l)
}

func (h *handler) oilNew(c *web.Ctx) error {
	return c.Render("oil_form", "Add oil", newMaster("/oils", nil))
}

func (h *handler) oilEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	o, err := h.svc.Oil(id)
	if err != nil {
		return err
	}
	n := web.FormatFloat
	return c.Render("oil_form", "Edit oil", oldMaster("/oils", map[string]string{"code": o.Code, "name": o.Name, "density": n(o.Density), "expansion": n(o.Expansion), "max_ffa": n(o.MaxFFA), "max_mi": n(o.MaxMI), "max_p": n(o.MaxP),
		"basis_ffa": n(o.BasisFFA), "deduct": n(o.Deduct), "spec_ffa": n(o.SpecFFA), "spec_pv": n(o.SpecPV), "spec_red": n(o.SpecRed), "spec_moist": n(o.SpecMoist), "active": web.Checked(o.Active)}))
}

func (h *handler) oilSave(c *web.Ctx) error {
	m, id, err := savedMaster(c, "/oils")
	if err != nil {
		return err
	}
	f := m.F
	o := domain.Oil{Meta: store.Meta{ID: id}, Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 60, true),
		Density: f.Float("density", "Density", 0.7, 1.1, true), Expansion: f.Float("expansion", "Change of density", 0, 0.002, true),
		MaxFFA: f.Float("max_ffa", "Highest FFA of crude", 0, 100, true), MaxMI: f.Float("max_mi", "Highest moisture and impurities", 0, 100, true), MaxP: f.Float("max_p", "Highest phosphorus", 0, 5000, false),
		BasisFFA: f.Float("basis_ffa", "FFA basis", 0, 100, true), Deduct: f.Float("deduct", "Deduction", 0, 100, true),
		SpecFFA: f.Float("spec_ffa", "Highest FFA of refined oil", 0, 100, true), SpecPV: f.Float("spec_pv", "Highest peroxide value", 0, 1000, true),
		SpecRed: f.Float("spec_red", "Highest red colour", 0, 1000, true), SpecMoist: f.Float("spec_moist", "Highest moisture", 0, 100, true), Active: m.active()}
	return finish(c, f, "oil_form", "Oil", m, "Oil saved.", func() (string, error) {
		_, err := h.svc.SaveOil(c.Actor(), o)
		return "/oils", err
	})
}

func (h *handler) supplierList(c *web.Ctx) error {
	flt, d, err := h.readFilter(c, 365, "", nil)
	if err != nil {
		return err
	}
	out := struct {
		filterForm
		Rows []domain.SupplierSum
	}{filterForm: d}
	if !d.F.OK() {
		return c.RenderInvalid("suppliers", "Suppliers", out)
	}
	if out.Rows, err = h.svc.SupplierRecord(flt); err != nil {
		return err
	}
	return c.Render("suppliers", "Suppliers", out)
}

func (h *handler) supplierNew(c *web.Ctx) error {
	return c.Render("supplier_form", "Add supplier", newMaster("/suppliers", nil))
}

func (h *handler) supplierEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Supplier(id)
	if err != nil {
		return err
	}
	return c.Render("supplier_form", "Edit supplier", oldMaster("/suppliers", map[string]string{"code": v.Code, "name": v.Name, "active": web.Checked(v.Active)}))
}

func (h *handler) supplierSave(c *web.Ctx) error {
	m, id, err := savedMaster(c, "/suppliers")
	if err != nil {
		return err
	}
	v := domain.Supplier{Meta: store.Meta{ID: id}, Code: m.F.Text("code", "Code", 20, true), Name: m.F.Text("name", "Name", 80, true), Active: m.active()}
	return finish(c, m.F, "supplier_form", "Supplier", m, "Supplier saved.", func() (string, error) {
		_, err := h.svc.SaveSupplier(c.Actor(), v)
		return "/suppliers", err
	})
}

type packRow struct {
	domain.Pack
	Oil domain.Oil
}

// NominalG is the nominal net weight at 20 °C.
func (p packRow) NominalG() float64 { return p.Litres * p.Oil.Density * 1000 }

func (h *handler) packList(c *web.Ctx) error {
	l, err := h.svc.Packs(false)
	if err != nil {
		return err
	}
	oils, err := h.svc.Oils(false)
	if err != nil {
		return err
	}
	rows := make([]packRow, 0, len(l))
	for _, p := range l {
		r := packRow{Pack: p}
		for _, o := range oils {
			if o.ID == p.OilID {
				r.Oil = o
			}
		}
		rows = append(rows, r)
	}
	return c.Render("packs", "Packs", rows)
}

type packForm struct {
	masterForm
	Oils []web.Option
}

func (h *handler) packForm(m masterForm) (packForm, error) {
	oils, err := h.oilOptions(true)
	return packForm{m, oils}, err
}

func (h *handler) packNew(c *web.Ctx) error {
	d, err := h.packForm(newMaster("/packs", nil))
	if err != nil {
		return err
	}
	return c.Render("pack_form", "Add pack", d)
}

func (h *handler) packEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	p, err := h.svc.Pack(id)
	if err != nil {
		return err
	}
	d, err := h.packForm(oldMaster("/packs", map[string]string{"code": p.Code, "name": p.Name, "oil_id": web.IDString(p.OilID), "litres": web.FormatFloat(p.Litres), "per_case": web.IDString(p.PerCase),
		"under": web.FormatFloat(p.Under), "months": web.IDString(p.Months), "active": web.Checked(p.Active)}))
	if err != nil {
		return err
	}
	return c.Render("pack_form", "Edit pack", d)
}

func (h *handler) packSave(c *web.Ctx) error {
	m, id, err := savedMaster(c, "/packs")
	if err != nil {
		return err
	}
	d, err := h.packForm(m)
	if err != nil {
		return err
	}
	f := m.F
	p := domain.Pack{Meta: store.Meta{ID: id}, Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 60, true), OilID: f.ID("oil_id", "Oil", true), Litres: f.Float("litres", "Content", 0.01, 1500, true),
		PerCase: f.Int("per_case", "Packs in a case", 1, 1000, true), Under: f.Float("under", "Allowed shortage", 0, 100000, true), Months: f.Int("months", "Shelf life", 1, 120, true), Active: m.active()}
	return finish(c, f, "pack_form", "Pack", d, "Pack saved.", func() (string, error) {
		_, err := h.svc.SavePack(c.Actor(), p)
		return "/packs", err
	})
}

func (h *handler) routeList(c *web.Ctx) error {
	l, err := h.svc.Routes(false)
	if err != nil {
		return err
	}
	return c.Render("routes", "Refining routes", l)
}

func (h *handler) routeShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Route(id)
	if err != nil {
		return err
	}
	return c.Render("route", v.Route.Name, v)
}

func (h *handler) routeNew(c *web.Ctx) error {
	return c.Render("route_form", "Add route", newMaster("/routes", nil))
}

func (h *handler) routeEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Route(id)
	if err != nil {
		return err
	}
	return c.Render("route_form", "Edit route", oldMaster(path("/routes/%d", id), map[string]string{"name": v.Route.Name, "note": v.Route.Note, "active": web.Checked(v.Route.Active)}))
}

func (h *handler) routeSave(c *web.Ctx) error {
	m, id, err := savedMaster(c, "/routes")
	if err != nil {
		return err
	}
	r := domain.Route{Meta: store.Meta{ID: id}, Name: m.F.Text("name", "Name", 60, true), Note: m.F.Text("note", "Note", 200, false), Active: m.active()}
	return finish(c, m.F, "route_form", "Route", m, "Route saved.", func() (string, error) {
		id, err := h.svc.SaveRoute(c.Actor(), r)
		return path("/routes/%d", id), err
	})
}

func readStage(f *web.Form) domain.StageRule {
	return domain.StageRule{Seq: int(f.Int("seq", "Position", 1, 20, true)), Name: f.Text("name", "Stage", 40, true), ByProduct: f.Text("by_product", "By-product", 40, false),
		Fixed: f.Float("fixed", "Fixed loss", 0, 50, true), Factor: f.Float("factor", "Loss for FFA", 0, 20, true), Retention: f.Float("retention", "Oil in the earth", 0, 100, true)}
}

func (h *handler) stageNew(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Route(id)
	if err != nil {
		return err
	}
	next := 1
	if n := len(v.Stages); n > 0 {
		next = v.Stages[n-1].Seq + 1
	}
	return c.Render("stage_form", "Add stage", newMaster(path("/routes/%d", id), map[string]string{"seq": path("%d", next), "fixed": "0", "factor": "0", "retention": "0"}))
}

func (h *handler) stageAdd(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	back := path("/routes/%d", id)
	m := masterForm{c.Form(), true, back}
	x := domain.RouteStage{RouteID: id, StageRule: readStage(m.F)}
	return finish(c, m.F, "stage_form", "Add stage", m, "Stage added.", func() (string, error) { return back, h.svc.SaveStage(c.Actor(), x) })
}

func (h *handler) stageEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, err := h.svc.Stage(id)
	if err != nil {
		return err
	}
	return c.Render("stage_form", "Edit stage", oldMaster(path("/routes/%d", x.RouteID), map[string]string{"seq": path("%d", x.Seq), "name": x.Name, "by_product": x.ByProduct,
		"fixed": web.FormatFloat(x.Fixed), "factor": web.FormatFloat(x.Factor), "retention": web.FormatFloat(x.Retention)}))
}

func (h *handler) stageSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	old, err := h.svc.Stage(id)
	if err != nil {
		return err
	}
	back := path("/routes/%d", old.RouteID)
	m := masterForm{c.Form(), false, back}
	old.StageRule = readStage(m.F)
	return finish(c, m.F, "stage_form", "Edit stage", m, "Stage saved. Batches that have started keep the old figures.", func() (string, error) {
		return back, h.svc.SaveStage(c.Actor(), old)
	})
}

func (h *handler) stageRemove(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	route, err := h.svc.RemoveStage(c.Actor(), id)
	if err != nil {
		return err
	}
	return c.Redirect(path("/routes/%d", route), "ok", "Stage removed.")
}

// lines splits a text area into its rows without empty ones.
func lines(text string) []string {
	var out []string
	for _, l := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func (h *handler) settings(c *web.Ctx) error {
	v, err := h.svc.Settings()
	if err != nil {
		return err
	}
	return c.Render("settings", "Plant rules", web.NewForm(map[string]string{"currency": v.Currency, "weigh_tol": web.FormatFloat(v.WeighTol), "balance_limit": web.FormatFloat(v.BalanceLimit),
		"pack_limit": web.FormatFloat(v.PackLimit), "prev_cargoes": strings.Join(v.PrevCargoes, "\n")}))
}

func (h *handler) settingsSave(c *web.Ctx) error {
	f := c.Form()
	v := domain.Settings{Currency: f.Text("currency", "Currency", 5, true), WeighTol: f.Float("weigh_tol", "Weighing difference", 0, 10, true),
		BalanceLimit: f.Float("balance_limit", "Balance limit", 0, 20, true), PackLimit: f.Float("pack_limit", "Packing loss", 0, 20, true), PrevCargoes: lines(f.Text("prev_cargoes", "Previous cargoes", 4000, false))}
	return finish(c, f, "settings", "Plant rules", f, "Plant rules saved.", func() (string, error) { return "/settings", h.svc.SaveSettings(c.Actor(), v) })
}
