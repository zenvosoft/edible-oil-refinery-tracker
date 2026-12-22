package handlers

import (
	"net/http"

	"zenvosoft.com/edible-oil-refinery-tracker/internal/domain"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/auth"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/fault"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/web"
)

func (h *handler) registerAPI(app *web.App) {
	app.API("GET /api/v1/tanks", auth.Viewer, h.apiTanks)
	app.API("GET /api/v1/deliveries/{number}", auth.Viewer, h.apiDelivery)
	app.API("POST /api/v1/deliveries/{number}/weighings", auth.Operator, h.apiWeigh)
	app.API("GET /api/v1/batches/{number}", auth.Viewer, h.apiBatch)
	app.API("POST /api/v1/batches/{number}/stages", auth.Operator, h.apiStage)
	app.API("GET /api/v1/lots/{lot}", auth.Viewer, h.apiLot)
	app.API("POST /api/v1/lots/{lot}/checks", auth.Operator, h.apiCheck)
}

func (h *handler) apiTanks(c *web.Ctx) error {
	l, err := h.svc.Tanks("", true)
	if err != nil {
		return err
	}
	out := []map[string]any{}
	for _, t := range l {
		out = append(out, map[string]any{"tank": t.Tank.Code, "kind": t.Tank.Kind, "oil": t.Oil.Code, "kg": round(t.Stock.Kg), "capacity_kg": t.Tank.Capacity, "ffa_percent": round(t.Stock.FFA)})
	}
	return c.JSON(http.StatusOK, out)
}

func (h *handler) deliveryJSON(c *web.Ctx, status int, number string) error {
	d, err := h.svc.DeliveryByNumber(number)
	if err != nil {
		return err
	}
	return c.JSON(status, map[string]any{"number": d.Number, "vehicle": d.Vehicle, "state": d.State, "invoiced_kg": d.Invoiced, "full_kg": d.Gross, "empty_kg": d.Tare,
		"net_kg": d.Net(), "short_kg": d.Short(), "claim": d.Claim(), "ffa_percent": d.FFA, "payable": round(d.Payable())})
}

func (h *handler) apiDelivery(c *web.Ctx) error {
	return h.deliveryJSON(c, http.StatusOK, c.R.PathValue("number"))
}

func (h *handler) apiWeigh(c *web.Ctx) error {
	d, err := h.svc.DeliveryByNumber(c.R.PathValue("number"))
	if err != nil {
		return err
	}
	var in struct {
		Weighing string  `json:"weighing"`
		Kg       float64 `json:"kg"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if in.Weighing != "full" && in.Weighing != "empty" {
		return fault.Invalid("weighing", "weighing must be full or empty.")
	}
	if err := h.svc.Weigh(c.Actor(), d.ID, in.Weighing == "empty", in.Kg); err != nil {
		return err
	}
	return h.deliveryJSON(c, http.StatusCreated, d.Number)
}

func (h *handler) batchJSON(c *web.Ctx, status int, id int64) error {
	v, err := h.svc.BatchDetail(id)
	if err != nil {
		return err
	}
	type stage struct {
		Stage    int     `json:"stage"`
		Name     string  `json:"name"`
		Done     bool    `json:"done"`
		In       float64 `json:"in_kg"`
		Out      float64 `json:"out_kg"`
		Loss     float64 `json:"loss_kg"`
		Expected float64 `json:"expected_loss_kg"`
	}
	stages := []stage{}
	for _, x := range v.Result.Stages {
		stages = append(stages, stage{x.Seq, x.Name, x.Done, x.In, x.Out, round(x.Loss), round(x.Expected)})
	}
	from := []string{}
	for _, d := range v.Sources.Deliveries {
		from = append(from, d.Number)
	}
	r := v.Result
	return c.JSON(status, map[string]any{"number": v.Number, "oil": v.Oil.Code, "state": v.State, "charge_kg": v.Charge, "charge_ffa_percent": round(v.ChargeFFA), "output_kg": r.Out, "yield_percent": round(r.Yield()),
		"loss_kg": round(r.Loss), "expected_loss_kg": round(r.Expected), "refining_factor": round(r.LossFactor), "unaccounted_kg": round(r.Unaccounted), "stages": stages, "deliveries": from})
}

func (h *handler) apiBatch(c *web.Ctx) error {
	b, err := h.svc.BatchByNumber(c.R.PathValue("number"))
	if err != nil {
		return err
	}
	return h.batchJSON(c, http.StatusOK, b.ID)
}

func (h *handler) apiStage(c *web.Ctx) error {
	b, err := h.svc.BatchByNumber(c.R.PathValue("number"))
	if err != nil {
		return err
	}
	var in struct {
		Out    float64 `json:"out_kg"`
		FFA    float64 `json:"ffa_percent"`
		Earth  float64 `json:"earth_kg"`
		ByKg   float64 `json:"by_product_kg"`
		ByFat  float64 `json:"by_product_fat_percent"`
		ByTank string  `json:"by_product_tank"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	x := domain.StageInput{Out: in.Out, FFA: in.FFA, Earth: in.Earth, ByKg: in.ByKg, ByFat: in.ByFat}
	if in.ByTank != "" {
		tanks, err := h.svc.Tanks(domain.TankByProduct, true)
		if err != nil {
			return err
		}
		for _, t := range tanks {
			if t.Tank.Code == in.ByTank {
				x.ByTank = t.Tank.ID
			}
		}
		if x.ByTank == 0 {
			return fault.Invalid("by_product_tank", "There is no by-product tank %s.", in.ByTank)
		}
	}
	if err := h.svc.FinishStage(c.Actor(), b.ID, x); err != nil {
		return err
	}
	return h.batchJSON(c, http.StatusCreated, b.ID)
}

func (h *handler) lotJSON(c *web.Ctx, status int, id int64) error {
	v, err := h.svc.RunDetail(id)
	if err != nil {
		return err
	}
	batches, deliveries := []string{}, []string{}
	for _, b := range v.Sources.Batches {
		batches = append(batches, b.Number)
	}
	for _, d := range v.Sources.Deliveries {
		deliveries = append(deliveries, d.Number)
	}
	r := v.Result
	return c.JSON(status, map[string]any{"lot": v.Lot, "pack": v.Pack.Code, "state": v.State, "best_before": web.FormatDate(v.BestBy), "nominal_g": round(v.NominalG), "checks": r.Checks, "mean_g": round(r.Mean), "too_light": r.Low,
		"packs": v.Packs, "oil_used_kg": v.Used, "loss_kg": round(r.Loss), "giveaway_kg": round(r.Giveaway), "batches": batches, "deliveries": deliveries})
}

func (h *handler) apiLot(c *web.Ctx) error {
	r, err := h.svc.RunByLot(c.R.PathValue("lot"))
	if err != nil {
		return err
	}
	return h.lotJSON(c, http.StatusOK, r.ID)
}

func (h *handler) apiCheck(c *web.Ctx) error {
	r, err := h.svc.RunByLot(c.R.PathValue("lot"))
	if err != nil {
		return err
	}
	var in struct {
		Net float64 `json:"net_g"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if _, err := h.svc.AddCheck(c.Actor(), r.ID, in.Net); err != nil {
		return err
	}
	return h.lotJSON(c, http.StatusCreated, r.ID)
}
