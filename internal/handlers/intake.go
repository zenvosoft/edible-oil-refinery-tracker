package handlers

import (
	"strings"

	"zenvosoft.com/edible-oil-refinery-tracker/internal/domain"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/auth"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/web"
)

var deliveryStates = []web.Option{{Value: domain.DeliveryArrived, Label: "On site"}, {Value: domain.DeliveryAccepted, Label: "Discharging"},
	{Value: domain.DeliveryDone, Label: "In tank"}, {Value: domain.DeliveryRejected, Label: "Rejected"}}

func (h *handler) deliveryList(c *web.Ctx) error {
	flt, d, err := h.readFilter(c, 0, "/deliveries.csv", deliveryStates)
	if err != nil {
		return err
	}
	out := struct {
		filterForm
		Rows  []domain.DeliveryRow
		Pager web.Pager
	}{filterForm: d}
	if !d.F.OK() {
		return c.RenderInvalid("deliveries", "Crude intake", out)
	}
	rows, err := h.svc.Deliveries(flt)
	if err != nil {
		return err
	}
	out.Rows, out.Pager = web.Paginate(c, rows, 30)
	return c.Render("deliveries", "Crude intake", out)
}

func (h *handler) deliveryCSV(c *web.Ctx) error {
	flt, d, err := h.readFilter(c, 0, "", deliveryStates)
	if err != nil {
		return err
	}
	if !d.F.OK() {
		return formFault(d.F)
	}
	list, err := h.svc.Deliveries(flt)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, x := range list {
		row := []string{x.Number, web.FormatDateTime(x.ArrivedAt), x.Supplier.Code, x.Oil.Code, x.Vehicle, x.Document, x.PrevCargo, x.State, dec(x.Invoiced), "", "", "", "", "", "", ""}
		if x.Tested {
			row[12], row[13] = dec(x.FFA), dec(x.MI)
		}
		if x.State == domain.DeliveryDone {
			row[9], row[10], row[11], row[14], row[15] = dec(x.Net()), dec(x.Short()), dec(x.ShortPct()), dec(x.DeductPct()), dec(x.Payable())
		}
		rows = append(rows, row)
	}
	return c.CSV("crude-intake.csv", []string{"Delivery", "Arrival", "Supplier", "Oil", "Vehicle", "Document", "Previous cargo", "State", "Invoiced kg", "Net kg", "Short kg", "Short percent",
		"FFA percent", "Moisture and impurities percent", "Quality deduction percent", "Payable " + d.Currency}, rows)
}

type arriveForm struct {
	F               *web.Form
	Oils, Suppliers []web.Option
	Cargoes         []string
}

func (h *handler) arriveForm(f *web.Form) (arriveForm, error) {
	d := arriveForm{F: f}
	var err error
	if d.Oils, err = h.oilOptions(true); err != nil {
		return d, err
	}
	if d.Suppliers, err = h.supplierOptions(true); err != nil {
		return d, err
	}
	set, err := h.svc.Settings()
	d.Cargoes = set.PrevCargoes
	return d, err
}

func (h *handler) deliveryNew(c *web.Ctx) error {
	d, err := h.arriveForm(web.NewForm(nil))
	if err != nil {
		return err
	}
	return c.Render("delivery_form", "Register tanker", d)
}

func (h *handler) deliveryArrive(c *web.Ctx) error {
	d, err := h.arriveForm(c.Form())
	if err != nil {
		return err
	}
	f := d.F
	n := domain.Delivery{Vehicle: f.Text("vehicle", "Vehicle", 30, true), SupplierID: f.ID("supplier_id", "Supplier", true), OilID: f.ID("oil_id", "Oil", true),
		Document: f.Text("document", "Delivery document", 40, true), Invoiced: f.Float("invoiced", "Invoiced weight", 1, 100000, true),
		Price: f.Float("price", "Price", 0, 1e6, true), PrevCargo: f.Text("prev_cargo", "Previous cargo", 60, true), SealsOK: f.Bool("seals_ok")}
	return finish(c, f, "delivery_form", "Register tanker", d, "Tanker registered. Weigh it and take the sample.", func() (string, error) {
		id, err := h.svc.Arrive(c.Actor(), n)
		return path("/deliveries/%d", id), err
	})
}

func (h *handler) deliveryShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.DeliveryDetail(id)
	if err != nil {
		return err
	}
	set, err := h.svc.Settings()
	if err != nil {
		return err
	}
	d := struct {
		domain.DeliveryPage
		F        *web.Form
		Tanks    []web.Option
		Currency string
	}{DeliveryPage: v, Currency: set.Currency}
	vals := map[string]string{"gross": web.FormatFloat(v.Gross), "tare": web.FormatFloat(v.Tare)}
	if v.Tested {
		vals["ffa"], vals["mi"], vals["p"] = web.FormatFloat(v.FFA), web.FormatFloat(v.MI), web.FormatFloat(v.P)
	}
	if v.Gross > 0 {
		vals["kg"] = web.FormatFloat(v.Gross)
	}
	if v.State == domain.DeliveryAccepted {
		vals["kg"] = ""
	}
	d.F = web.NewForm(vals)
	if d.Tanks, err = h.tankOptions(domain.TankCrude, v.OilID, false); err != nil {
		return err
	}
	return c.Render("delivery", "Delivery "+v.Number, d)
}

func (h *handler) weigh(c *web.Ctx, tare bool, done string) error {
	return act(c, "/deliveries/%d", done, func(id int64, f *web.Form) error {
		kg := f.Float("kg", "Weight", 1, 200000, true)
		if !f.OK() {
			return formFault(f)
		}
		return h.svc.Weigh(c.Actor(), id, tare, kg)
	})
}

func (h *handler) deliveryFull(c *web.Ctx) error { return h.weigh(c, false, "Full weight saved.") }
func (h *handler) deliveryEmpty(c *web.Ctx) error {
	return h.weigh(c, true, "Empty weight saved. The oil is in the tank.")
}

func (h *handler) deliveryTest(c *web.Ctx) error {
	return act(c, "/deliveries/%d", "Laboratory result saved.", func(id int64, f *web.Form) error {
		ffa, mi, p := f.Float("ffa", "FFA", 0, 100, true), f.Float("mi", "Moisture and impurities", 0, 100, true), f.Float("p", "Phosphorus", 0, 5000, false)
		if !f.OK() {
			return formFault(f)
		}
		return h.svc.Test(c.Actor(), id, ffa, mi, p)
	})
}

func (h *handler) deliveryAccept(c *web.Ctx) error {
	return act(c, "/deliveries/%d", "Accepted. Discharge, then weigh the empty vehicle.", func(id int64, f *web.Form) error {
		tank := f.ID("tank_id", "Tank", true)
		why, err := reason(f, false)
		if err != nil {
			return err
		}
		return h.svc.Accept(c.Actor(), c.User.Can(auth.Supervisor), id, tank, why)
	})
}

func (h *handler) deliveryReject(c *web.Ctx) error {
	return act(c, "/deliveries/%d", "Delivery rejected.", func(id int64, f *web.Form) error {
		why, err := reason(f, true)
		if err != nil {
			return err
		}
		return h.svc.Reject(c.Actor(), id, why)
	})
}

func (h *handler) deliveryCorrect(c *web.Ctx) error {
	return act(c, "/deliveries/%d", "Weights corrected. The tank was adjusted.", func(id int64, f *web.Form) error {
		gross, tare := f.Float("gross", "Full weight", 1, 200000, true), f.Float("tare", "Empty weight", 1, 200000, true)
		why, err := reason(f, true)
		if err != nil {
			return err
		}
		return h.svc.Correct(c.Actor(), id, gross, tare, why)
	})
}

func (h *handler) importForm(c *web.Ctx) error {
	return c.Render("import", "Import weights", web.NewForm(nil))
}

func (h *handler) importRun(c *web.Ctx) error {
	f := c.Form()
	text := f.Get("text")
	if text == "" {
		raw, err := c.Upload("file")
		if err != nil {
			f.Absorb(err)
			return c.RenderInvalid("import", "Import weights", f)
		}
		text = strings.ToValidUTF8(string(raw), "?")
	}
	n, err := h.svc.ImportWeights(c.Actor(), text)
	if err == nil {
		return c.Redirect("/deliveries", "ok", path("Weighings booked: %d.", n))
	}
	if !f.Absorb(err) {
		return err
	}
	return c.RenderInvalid("import", "Import weights", f)
}

func (h *handler) tankList(c *web.Ctx) error {
	list, err := h.svc.Tanks("", false)
	if err != nil {
		return err
	}
	return c.Render("tanks", "Tanks", list)
}

var tankKinds = []web.Option{{Value: domain.TankCrude, Label: "Crude oil"}, {Value: domain.TankRefined, Label: "Refined oil"}, {Value: domain.TankByProduct, Label: "By-product"}}

func (h *handler) tankShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.TankDetail(id)
	if err != nil {
		return err
	}
	set, err := h.svc.Settings()
	if err != nil {
		return err
	}
	d := struct {
		domain.TankPage
		F        *web.Form
		Currency string
		Rows     []domain.MoveRow
		Pager    web.Pager
	}{TankPage: v, F: web.NewForm(map[string]string{"temp": "20"}), Currency: set.Currency}
	d.Rows, d.Pager = web.Paginate(c, v.Moves, 40)
	return c.Render("tank", "Tank "+v.Tank.Code, d)
}

type tankForm struct {
	masterForm
	Kinds, Oils []web.Option
}

func (h *handler) tankForm(m masterForm) (tankForm, error) {
	oils, err := h.oilOptions(true)
	return tankForm{m, tankKinds, oils}, err
}

func (h *handler) tankNew(c *web.Ctx) error {
	d, err := h.tankForm(newMaster("/tanks", map[string]string{"kind": domain.TankCrude}))
	if err != nil {
		return err
	}
	return c.Render("tank_form", "Add tank", d)
}

func (h *handler) tankEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	t, err := h.svc.Tank(id)
	if err != nil {
		return err
	}
	d, err := h.tankForm(oldMaster(path("/tanks/%d", id), map[string]string{"code": t.Code, "name": t.Name, "kind": t.Kind, "oil_id": web.IDString(t.OilID), "capacity": web.FormatFloat(t.Capacity), "active": web.Checked(t.Active)}))
	if err != nil {
		return err
	}
	return c.Render("tank_form", "Edit tank", d)
}

func (h *handler) tankSave(c *web.Ctx) error {
	m, id, err := savedMaster(c, "/tanks")
	if err != nil {
		return err
	}
	d, err := h.tankForm(m)
	if err != nil {
		return err
	}
	f := m.F
	t := domain.Tank{Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 60, true), Kind: f.Choice("kind", "Kind", tankKinds, true),
		OilID: f.ID("oil_id", "Oil", false), Capacity: f.Float("capacity", "Capacity", 1, 1e8, true), Active: m.active()}
	t.ID = id
	return finish(c, f, "tank_form", "Tank", d, "Tank saved.", func() (string, error) {
		id, err := h.svc.SaveTank(c.Actor(), t)
		return path("/tanks/%d", id), err
	})
}

func (h *handler) tankCount(c *web.Ctx) error {
	return act(c, "/tanks/%d", "Stock count saved. A production manager posts the difference.", func(id int64, f *web.Form) error {
		n := domain.Count{TankID: id, Measured: f.Float("measured", "Weight", 0, 1e8, false), Litres: f.Float("litres", "Volume", 0, 1e8, false), Temp: f.Float("temp", "Temperature", -20, 280, false)}
		byLitres := f.Get("litres") != ""
		if byLitres == (f.Get("measured") != "") {
			f.Fail("measured", "Enter either the kilograms or the litres.")
		}
		if byLitres && f.Get("temp") == "" {
			f.Fail("temp", "Enter the temperature of the oil.")
		}
		if !f.OK() {
			return formFault(f)
		}
		return h.svc.AddCount(c.Actor(), n, byLitres)
	})
}

func (h *handler) tankShip(c *web.Ctx) error {
	return act(c, "/tanks/%d", "Shipment booked.", func(id int64, f *web.Form) error {
		kg, note := f.Float("kg", "Weight", 0.001, 1e8, true), f.Text("note", "Customer and document", 120, true)
		if !f.OK() {
			return formFault(f)
		}
		return h.svc.Ship(c.Actor(), id, kg, note)
	})
}

func (h *handler) closeCount(c *web.Ctx, post bool, done string) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	why, err := reason(c.Form(), true)
	if err != nil {
		return err
	}
	tank, err := h.svc.CloseCount(c.Actor(), id, post, why)
	if err != nil {
		return err
	}
	return c.Redirect(path("/tanks/%d", tank), "ok", done)
}

func (h *handler) countPost(c *web.Ctx) error { return h.closeCount(c, true, "Difference posted.") }
func (h *handler) countDrop(c *web.Ctx) error { return h.closeCount(c, false, "Stock count dropped.") }
