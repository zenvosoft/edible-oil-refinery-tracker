package handlers

import (
	"zenvosoft.com/edible-oil-refinery-tracker/internal/domain"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/web"
)

func (h *handler) losses(c *web.Ctx) error {
	flt, d, err := h.readFilter(c, 30, "/losses.csv", nil)
	if err != nil {
		return err
	}
	out := struct {
		filterForm
		R    domain.Report
		Bars []web.Point
	}{filterForm: d}
	if !d.F.OK() {
		return c.RenderInvalid("losses", "Losses", out)
	}
	if out.R, err = h.svc.Losses(flt); err != nil {
		return err
	}
	for _, x := range out.R.Stages {
		out.Bars = append(out.Bars, web.Point{Label: x.Name, Value: x.Loss, Text: path("%s kg, expected %s kg", dec(x.Loss), dec(x.Expected))})
	}
	var pack float64
	for _, o := range out.R.Oils {
		pack += max(0, o.PackLoss)
	}
	if pack > 0 {
		out.Bars = append(out.Bars, web.Point{Label: "Packing", Value: pack, Text: dec(pack) + " kg"})
	}
	return c.Render("losses", "Losses", out)
}

func (h *handler) lossesCSV(c *web.Ctx) error {
	flt, d, err := h.readFilter(c, 30, "", nil)
	if err != nil {
		return err
	}
	if !d.F.OK() {
		return formFault(d.F)
	}
	r, err := h.svc.Losses(flt)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, x := range r.Stages {
		rows = append(rows, []string{"stage", x.Name, dec(x.In), dec(x.Loss), dec(x.LossPct()), dec(x.Expected), dec(x.Over()), dec(x.OverValue)})
	}
	for _, x := range r.Oils {
		rows = append(rows, []string{"oil", x.Oil.Code, dec(x.Charge), dec(x.Loss), dec(x.LossPct()), dec(x.Expected), dec(x.Over()), dec(x.OverValue)},
			[]string{"packing", x.Oil.Code, dec(x.PackUsed), dec(x.PackLoss), dec(x.PackLossPct()), "", "", dec(x.PackValue)})
	}
	return c.CSV("losses.csv", []string{"Kind", "Name", "Oil in kg", "Loss kg", "Loss percent", "Expected kg", "Above expected kg", "Value " + d.Currency}, rows)
}

func (h *handler) balance(c *web.Ctx) error {
	flt, d, err := h.readFilter(c, 30, "/balance.csv", nil)
	if err != nil {
		return err
	}
	out := struct {
		filterForm
		Rows []domain.Balance
		Kind []domain.Balance
	}{filterForm: d}
	if !d.F.OK() {
		return c.RenderInvalid("balance", "Material balance", out)
	}
	if out.Rows, err = h.svc.Balances(flt); err != nil {
		return err
	}
	// One sum for each kind of tank, in the order of the rows.
	for _, r := range out.Rows {
		if n := len(out.Kind); n == 0 || out.Kind[n-1].Kind != r.Kind {
			out.Kind = append(out.Kind, domain.Balance{Name: "All", Kind: r.Kind})
		}
		k := &out.Kind[len(out.Kind)-1]
		k.Opening += r.Opening
		k.In += r.In
		k.Made += r.Made
		k.Back += r.Back
		k.Used += r.Used
		k.Shipped += r.Shipped
		k.Counted += r.Counted
		k.Closing += r.Closing
	}
	return c.Render("balance", "Material balance", out)
}

func (h *handler) balanceCSV(c *web.Ctx) error {
	flt, d, err := h.readFilter(c, 30, "", nil)
	if err != nil {
		return err
	}
	if !d.F.OK() {
		return formFault(d.F)
	}
	list, err := h.svc.Balances(flt)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, b := range list {
		rows = append(rows, []string{b.Name, b.Kind, dec(b.Opening), dec(b.In), dec(b.Made), dec(b.Back), dec(b.Used), dec(b.Shipped), dec(b.Counted), dec(b.Closing)})
	}
	return c.CSV("material-balance.csv", []string{"Tank", "Kind", "Opening kg", "Delivered kg", "From refining kg", "Pumped back kg", "Charged or packed kg", "Shipped kg", "Stock counts kg", "Closing kg"}, rows)
}
