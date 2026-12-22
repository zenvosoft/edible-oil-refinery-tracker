package handlers

import (
	"time"

	"zenvosoft.com/edible-oil-refinery-tracker/internal/domain"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/web"
)

var batchStates = []web.Option{{Value: domain.BatchRunning, Label: "Running"}, {Value: domain.BatchTesting, Label: "To test and release"},
	{Value: domain.BatchReleased, Label: "Released"}, {Value: domain.BatchRecycled, Label: "Back to crude"}, {Value: domain.BatchVoid, Label: "Cancelled"}}

func (h *handler) batchList(c *web.Ctx) error {
	flt, d, err := h.readFilter(c, 0, "/batches.csv", batchStates)
	if err != nil {
		return err
	}
	out := struct {
		filterForm
		Rows  []domain.BatchRow
		Pager web.Pager
	}{filterForm: d}
	if !d.F.OK() {
		return c.RenderInvalid("batches", "Refining batches", out)
	}
	rows, err := h.svc.Batches(flt)
	if err != nil {
		return err
	}
	out.Rows, out.Pager = web.Paginate(c, rows, 30)
	return c.Render("batches", "Refining batches", out)
}

func (h *handler) batchCSV(c *web.Ctx) error {
	flt, d, err := h.readFilter(c, 0, "", batchStates)
	if err != nil {
		return err
	}
	if !d.F.OK() {
		return formFault(d.F)
	}
	list, err := h.svc.Batches(flt)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, x := range list {
		r := x.Result
		row := []string{x.Number, x.Oil.Code, x.Route.Name, web.FormatDateTime(x.StartedAt), x.State, dec(r.Charge), dec(x.ChargeFFA), dec(x.ChargeMI), "", "", "", "", "", "", "", x.Cause}
		if r.Complete {
			copy(row[8:], []string{dec(r.Out), dec(r.Yield()), dec(r.Loss), dec(r.Expected), dec(r.LossFactor), dec(r.Unaccounted), dec(r.OverValue)})
		}
		rows = append(rows, row)
	}
	return c.CSV("refining-batches.csv", []string{"Batch", "Oil", "Route", "Start", "State", "Charge kg", "FFA percent", "Moisture and impurities percent", "Output kg", "Yield percent", "Loss kg", "Expected loss kg",
		"Refining factor", "Not accounted for kg", "Loss above expected " + d.Currency, "Cause"}, rows)
}

type batchForm struct {
	F             *web.Form
	Routes, Tanks []web.Option
}

func (h *handler) batchForm(f *web.Form) (batchForm, error) {
	d := batchForm{F: f}
	l, err := h.svc.Routes(true)
	if d.Routes, err = options(l, err, func(r domain.RouteView) (int64, string) { return r.Route.ID, r.Route.Name }); err != nil {
		return d, err
	}
	d.Tanks, err = h.tankOptions(domain.TankCrude, 0, true)
	return d, err
}

func (h *handler) batchNew(c *web.Ctx) error {
	d, err := h.batchForm(web.NewForm(map[string]string{"tank_id": c.Query("tank")}))
	if err != nil {
		return err
	}
	return c.Render("batch_form", "Start batch", d)
}

func (h *handler) batchStart(c *web.Ctx) error {
	d, err := h.batchForm(c.Form())
	if err != nil {
		return err
	}
	f := d.F
	number, route, tank := f.Text("number", "Batch number", 30, true), f.ID("route_id", "Route", true), f.ID("tank_id", "Tank", true)
	kg, note := f.Float("kg", "Charge", 1, 1e7, true), f.Text("note", "Note", 200, false)
	return finish(c, f, "batch_form", "Start batch", d, "Batch started. The crude is booked out of the tank.", func() (string, error) {
		id, err := h.svc.StartBatch(c.Actor(), number, route, tank, kg, note)
		return path("/batches/%d", id), err
	})
}

type batchPage struct {
	domain.BatchPage
	F                       *web.Form
	Next                    *domain.BatchStage
	In                      float64
	Refined, CrudeTanks, By []web.Option
	Repeats                 []web.Option
	Currency                string
}

func (h *handler) batchShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.BatchDetail(id)
	if err != nil {
		return err
	}
	vals := map[string]string{"cause": v.Cause}
	if v.Tested {
		vals["ffa"], vals["pv"], vals["red"], vals["moist"] = web.FormatFloat(v.LabFFA), web.FormatFloat(v.LabPV), web.FormatFloat(v.LabRed), web.FormatFloat(v.LabMoist)
	}
	d := batchPage{BatchPage: v, F: web.NewForm(vals), In: v.Result.Out}
	set, err := h.svc.Settings()
	if err != nil {
		return err
	}
	d.Currency = set.Currency
	for i, x := range v.Batch.Stages {
		if !x.Done && d.Next == nil && v.State == domain.BatchRunning {
			d.Next = &v.Batch.Stages[i]
		}
		d.Repeats = append(d.Repeats, web.Option{Value: web.IDString(int64(x.Seq)), Label: path("%d %s", x.Seq, x.Name)})
	}
	if d.Refined, err = h.tankOptions(domain.TankRefined, v.OilID, false); err != nil {
		return err
	}
	if d.CrudeTanks, err = h.tankOptions(domain.TankCrude, v.OilID, false); err != nil {
		return err
	}
	if d.By, err = h.tankOptions(domain.TankByProduct, 0, false); err != nil {
		return err
	}
	return c.Render("batch", "Batch "+v.Number, d)
}

func (h *handler) batchStage(c *web.Ctx) error {
	return act(c, "/batches/%d", "Stage finished.", func(id int64, f *web.Form) error {
		in := domain.StageInput{Out: f.Float("out", "Oil out", 0.001, 1e7, true), FFA: f.Float("ffa", "FFA", 0, 100, true), Earth: f.Float("earth", "Bleaching earth", 0, 1e6, false),
			ByKg: f.Float("by_kg", "By-product", 0, 1e7, false), ByFat: f.Float("by_fat", "Fat content", 0, 100, false), ByTank: f.ID("by_tank", "By-product tank", false)}
		if !f.OK() {
			return formFault(f)
		}
		return h.svc.FinishStage(c.Actor(), id, in)
	})
}

// onBatch handles the small forms that need only a reason.
func (h *handler) onBatch(c *web.Ctx, done string, do func(actor string, id int64, why string) error) error {
	return act(c, "/batches/%d", done, func(id int64, f *web.Form) error {
		why, err := reason(f, true)
		if err != nil {
			return err
		}
		return do(c.Actor(), id, why)
	})
}

func (h *handler) batchUndo(c *web.Ctx) error {
	return h.onBatch(c, "The last stage is open again.", h.svc.UndoStage)
}

func (h *handler) batchCancel(c *web.Ctx) error {
	return h.onBatch(c, "Batch cancelled. The crude is back in its tank.", h.svc.VoidBatch)
}

func (h *handler) batchTest(c *web.Ctx) error {
	return act(c, "/batches/%d", "Laboratory result saved.", func(id int64, f *web.Form) error {
		ffa, pv := f.Float("ffa", "FFA", 0, 100, true), f.Float("pv", "Peroxide value", 0, 1000, true)
		red, moist := f.Float("red", "Red colour", 0, 1000, true), f.Float("moist", "Moisture", 0, 100, true)
		if !f.OK() {
			return formFault(f)
		}
		return h.svc.TestBatch(c.Actor(), id, ffa, pv, red, moist)
	})
}

func (h *handler) batchExplain(c *web.Ctx) error {
	return act(c, "/batches/%d", "Cause saved.", func(id int64, f *web.Form) error {
		cause := f.Text("cause", "Cause", 300, true)
		if !f.OK() {
			return formFault(f)
		}
		return h.svc.ExplainBatch(c.Actor(), id, cause)
	})
}

func (h *handler) batchRelease(c *web.Ctx) error {
	return act(c, "/batches/%d", "Batch released into the refined tank.", func(id int64, f *web.Form) error {
		tank := f.ID("tank_id", "Refined tank", true)
		if !f.OK() {
			return formFault(f)
		}
		return h.svc.Release(c.Actor(), id, tank)
	})
}

func (h *handler) batchRepeat(c *web.Ctx) error {
	return act(c, "/batches/%d", "The stage was added again.", func(id int64, f *web.Form) error {
		seq := f.Int("seq", "Stage", 1, 1000, true)
		why, err := reason(f, true)
		if err != nil {
			return err
		}
		return h.svc.Repeat(c.Actor(), id, seq, why)
	})
}

func (h *handler) batchRecycle(c *web.Ctx) error {
	return act(c, "/batches/%d", "The oil is back in a crude tank.", func(id int64, f *web.Form) error {
		tank := f.ID("tank_id", "Crude tank", true)
		why, err := reason(f, true)
		if err != nil {
			return err
		}
		return h.svc.Recycle(c.Actor(), id, tank, why)
	})
}

var runStates = []web.Option{{Value: domain.RunOpen, Label: "Running"}, {Value: domain.RunDone, Label: "Finished"}, {Value: domain.RunVoid, Label: "Cancelled"}}

func (h *handler) runList(c *web.Ctx) error {
	flt, d, err := h.readFilter(c, 0, "/runs.csv", runStates)
	if err != nil {
		return err
	}
	out := struct {
		filterForm
		Rows  []domain.RunRow
		Pager web.Pager
	}{filterForm: d}
	if !d.F.OK() {
		return c.RenderInvalid("runs", "Packing", out)
	}
	rows, err := h.svc.Runs(flt)
	if err != nil {
		return err
	}
	out.Rows, out.Pager = web.Paginate(c, rows, 30)
	return c.Render("runs", "Packing", out)
}

func (h *handler) runCSV(c *web.Ctx) error {
	flt, d, err := h.readFilter(c, 0, "", runStates)
	if err != nil {
		return err
	}
	if !d.F.OK() {
		return formFault(d.F)
	}
	list, err := h.svc.Runs(flt)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, x := range list {
		r := x.Result
		row := []string{x.Lot, x.Pack.Code, x.Oil.Code, x.Tank.Code, x.Line, web.FormatDateTime(x.StartedAt), web.FormatDate(x.BestBy), x.State, dec(x.NominalG), "", "", "", "", "", "", "", "", x.Cause}
		if r.Checks > 0 {
			row[9] = dec(r.Mean)
		}
		if x.State == domain.RunDone {
			copy(row[10:], []string{path("%d", x.Packs), path("%d", x.Rejects), dec(x.Used), dec(r.Packed), dec(r.Giveaway), dec(r.Loss), dec(x.LossPct())})
		}
		rows = append(rows, row)
	}
	return c.CSV("packing-lots.csv", []string{"Lot", "Pack", "Oil", "Tank", "Line", "Start", "Best before", "State", "Nominal g", "Mean g", "Good packs", "Rejected packs", "Oil used kg", "Oil in packs kg",
		"Giveaway kg", "Loss kg", "Loss percent", "Cause"}, rows)
}

type runForm struct {
	F            *web.Form
	Packs, Tanks []web.Option
}

func (h *handler) runForm(f *web.Form) (runForm, error) {
	d := runForm{F: f}
	l, err := h.svc.Packs(true)
	if d.Packs, err = options(l, err, func(p domain.Pack) (int64, string) { return p.ID, p.Label() }); err != nil {
		return d, err
	}
	d.Tanks, err = h.tankOptions(domain.TankRefined, 0, true)
	return d, err
}

func (h *handler) runNew(c *web.Ctx) error {
	d, err := h.runForm(web.NewForm(map[string]string{"lot": "L" + time.Now().Format("060102-1504")}))
	if err != nil {
		return err
	}
	return c.Render("run_form", "Start packing", d)
}

func (h *handler) runStart(c *web.Ctx) error {
	d, err := h.runForm(c.Form())
	if err != nil {
		return err
	}
	f := d.F
	lot, line, pack, tank := f.Text("lot", "Lot", 30, true), f.Text("line", "Line", 30, true), f.ID("pack_id", "Pack", true), f.ID("tank_id", "Tank", true)
	return finish(c, f, "run_form", "Start packing", d, "Packing started. Check the net weight of some packs.", func() (string, error) {
		id, err := h.svc.StartRun(c.Actor(), lot, pack, tank, line)
		return path("/runs/%d", id), err
	})
}

func (h *handler) runShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.RunDetail(id)
	if err != nil {
		return err
	}
	set, err := h.svc.Settings()
	if err != nil {
		return err
	}
	return c.Render("run", "Lot "+v.Lot, struct {
		domain.RunPage
		F        *web.Form
		Currency string
	}{v, web.NewForm(nil), set.Currency})
}

func (h *handler) runCheck(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	net := f.Float("net_g", "Net weight", 0.1, 1e6, true)
	if !f.OK() {
		return formFault(f)
	}
	low, err := h.svc.AddCheck(c.Actor(), id, net)
	if err != nil {
		return err
	}
	msg := "Weight saved."
	if low {
		msg = "Weight saved. This pack is too light: hold the packs since the last good check and adjust the filler."
	}
	return c.Redirect(path("/runs/%d", id), "ok", msg)
}

func (h *handler) runFinish(c *web.Ctx) error {
	return act(c, "/runs/%d", "Lot finished.", func(id int64, f *web.Form) error {
		used, packs, rejects := f.Float("used", "Oil used", 0.001, 1e7, true), f.Int("packs", "Good packs", 0, 1e8, true), f.Int("rejects", "Rejected packs", 0, 1e8, false)
		cause := f.Text("cause", "Cause", 300, false)
		if !f.OK() {
			return formFault(f)
		}
		return h.svc.FinishRun(c.Actor(), id, used, packs, rejects, cause)
	})
}

func (h *handler) runCancel(c *web.Ctx) error {
	return act(c, "/runs/%d", "Lot cancelled.", func(id int64, f *web.Form) error {
		why, err := reason(f, true)
		if err != nil {
			return err
		}
		return h.svc.VoidRun(c.Actor(), id, why)
	})
}
