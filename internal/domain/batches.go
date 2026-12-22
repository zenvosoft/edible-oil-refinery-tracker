package domain

import (
	"fmt"
	"slices"

	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/audit"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/fault"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/store"
)

// StageResult is a finished stage with its loss.
type StageResult struct {
	BatchStage
	Loss     float64 // in − out
	Expected float64
	Fat      float64 // oil and fatty acids found in the by-product
}

// Over is the loss above the expected loss.
func (r StageResult) Over() float64 { return r.Loss - r.Expected }

// LossPct is the loss in % of the oil that entered.
func (r StageResult) LossPct() float64 { return share(r.Loss, r.In) }

// ExpectedPct is the expected loss in % of the oil that entered.
func (r StageResult) ExpectedPct() float64 { return share(r.Expected, r.In) }

// Judge calculates one stage:
//
//	loss     = in − out
//	expected = in × fixed ÷ 100
//	         + in × (FFA in − FFA out) ÷ 100 × factor
//	         + earth × retention ÷ 100
//	fat      = by-product × fat content ÷ 100
func Judge(x BatchStage) StageResult {
	r := StageResult{BatchStage: x}
	if !x.Done {
		return r
	}
	r.Loss = r3(x.In - x.Out)
	r.Expected = x.In*x.Fixed/100 + x.In*max(0, x.FFAIn-x.FFAOut)/100*x.Factor + x.Earth*x.Retention/100
	r.Fat = x.ByKg * x.ByFat / 100
	return r
}

// BatchResult is the material balance of a batch.
type BatchResult struct {
	Stages       []StageResult
	Started      bool // at least one stage is finished
	Complete     bool
	Charge       float64
	Out          float64 // after the last finished stage
	FFA          float64
	Loss         float64
	Expected     float64
	Fat          float64
	Removed      float64 // moisture and impurities that came with the crude
	Unaccounted  float64
	LossFactor   float64
	OverValue    float64
	OutsideLimit bool
}

// Yield is the output in % of the charge.
func (r BatchResult) Yield() float64 { return share(r.Out, r.Charge) }

// LossPct is the loss in % of the charge.
func (r BatchResult) LossPct() float64 { return share(r.Loss, r.Charge) }

// Over is the loss above the expected loss.
func (r BatchResult) Over() float64 { return r.Loss - r.Expected }

// UnaccountedPct is the part nobody can explain in % of the charge.
func (r BatchResult) UnaccountedPct() float64 { return share(r.Unaccounted, r.Charge) }

// Calculate works out a batch:
//
//	unaccounted    = charge − output − fat in by-products − charge × (moisture and impurities) ÷ 100
//	refining factor = loss in % ÷ FFA of the crude in %
func Calculate(b Batch) BatchResult {
	r := BatchResult{Charge: b.Charge, Out: b.Charge, FFA: b.ChargeFFA, Complete: len(b.Stages) > 0}
	for _, x := range b.Stages {
		j := Judge(x)
		r.Stages = append(r.Stages, j)
		if !x.Done {
			r.Complete = false
			continue
		}
		r.Started, r.Out, r.FFA = true, x.Out, x.FFAOut
		r.Loss += j.Loss
		r.Expected += j.Expected
		r.Fat += j.Fat
	}
	r.Loss = r3(r.Loss)
	if r.Started {
		r.Removed = b.Charge * b.ChargeMI / 100
		r.Unaccounted = r3(b.Charge - r.Out - r.Fat - r.Removed)
		if b.ChargeFFA > 0 {
			r.LossFactor = r.LossPct() / b.ChargeFFA
		}
		r.OverValue = r.Over() / 1000 * b.Cost
		r.OutsideLimit = r.Complete && max(r.UnaccountedPct(), -r.UnaccountedPct()) > b.Limit
	}
	return r
}

// failures compares the laboratory result with the limits for refined oil.
func failures(b Batch, o Oil) []string {
	var out []string
	add := func(name string, got, limit float64, unit string) {
		if got > limit {
			out = append(out, fmt.Sprintf("%s %s%s is above %s%s.", name, num(got), unit, num(limit), unit))
		}
	}
	add("FFA", b.LabFFA, o.SpecFFA, "%")
	add("Peroxide value", b.LabPV, o.SpecPV, " meq/kg")
	add("Red colour", b.LabRed, o.SpecRed, "")
	add("Moisture", b.LabMoist, o.SpecMoist, "%")
	return out
}

// StartBatch takes crude oil from a tank into a new batch. The batch keeps
// the average quality and cost of the tank and a copy of the route.
func (s *Service) StartBatch(actor, number string, route, tank int64, kg float64, note string) (int64, error) {
	b := Batch{Number: number, RouteID: route, CrudeTank: tank, Charge: r3(kg), Note: note, State: BatchRunning, StartedAt: now()}
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.batches.First(tx, func(x Batch) bool { return same(x.Number, number) }); dup {
			return fault.Invalid("number", "Batch %s already exists.", number)
		}
		r, err := s.routes.Get(tx, route)
		if err != nil || !r.Active {
			return fault.Invalid("route_id", "Choose a route that is in use.")
		}
		stages := s.routeStages(tx, route)
		if len(stages) == 0 {
			return fault.Invalid("route_id", "Route %s has no stages yet.", r.Name)
		}
		for _, x := range stages {
			b.Stages = append(b.Stages, BatchStage{StageRule: x.StageRule})
		}
		t, err := s.tanks.Get(tx, tank)
		if err != nil || t.Kind != TankCrude || !t.Active {
			return fault.Invalid("tank_id", "Choose a crude tank.")
		}
		if err := s.batches.Insert(tx, &b); err != nil {
			return err
		}
		have, err := s.take(tx, actor, Move{TankID: tank, Kg: b.Charge, Kind: MoveCharge, RefID: b.ID, Note: number})
		if err != nil {
			return err
		}
		b.OilID, b.ChargeFFA, b.ChargeMI, b.Cost, b.Limit = t.OilID, have.FFA, have.MI, have.Cost, s.rules(tx).BalanceLimit
		if err := s.batches.Update(tx, &b); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "started", "batch", b.ID, fmt.Sprintf("%s: %s kg from %s, FFA %s%%, %s", number, num(kg), t.Code, num(have.FFA), r.Name))
	})
	return b.ID, err
}

// onBatch changes one batch inside a transaction. The stages are copied
// first, so that a refused change leaves the stored record alone.
func (s *Service) onBatch(actor string, id int64, do func(tx *store.Tx, b *Batch) (action, detail string, err error)) error {
	return s.db.Update(func(tx *store.Tx) error {
		b, err := s.batches.Get(tx, id)
		if err != nil {
			return err
		}
		b.Stages = slices.Clone(b.Stages)
		action, detail, err := do(tx, &b)
		if err != nil {
			return err
		}
		if err := s.batches.Update(tx, &b); err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "batch", id, detail)
	})
}

// next is the index of the first stage that is not finished, or −1.
func (b Batch) next() int {
	return slices.IndexFunc(b.Stages, func(x BatchStage) bool { return !x.Done })
}

// StageInput is what the operator measures at the end of a stage.
type StageInput struct {
	Out, FFA, Earth, ByKg, ByFat float64
	ByTank                       int64
}

// FinishStage records the result of the next stage of a batch.
func (s *Service) FinishStage(actor string, id int64, in StageInput) error {
	return s.onBatch(actor, id, func(tx *store.Tx, b *Batch) (string, string, error) {
		if b.State != BatchRunning {
			return "", "", fault.Invalid("", "Batch %s is not running.", b.Number)
		}
		i := b.next()
		x := &b.Stages[i]
		x.In, x.FFAIn = b.Charge, b.ChargeFFA
		if i > 0 {
			x.In, x.FFAIn = b.Stages[i-1].Out, b.Stages[i-1].FFAOut
		}
		switch {
		case !(in.Out > 0):
			return "", "", fault.Invalid("out", "Enter the oil that left the stage.")
		case in.Out > x.In:
			return "", "", fault.Invalid("out", "%s kg entered %s. More cannot come out.", num(x.In), x.Name)
		case in.FFA < 0 || in.FFA > 100 || in.ByFat < 0 || in.ByFat > 100 || in.Earth < 0 || in.ByKg < 0:
			return "", "", fault.Invalid("", "FFA and fat must be between 0 and 100%%, weights cannot be negative.")
		case in.FFA > x.FFAIn+0.5:
			return "", "", fault.Invalid("ffa", "FFA %s%% after %s is much more than the %s%% before it. Measure again.", num(in.FFA), x.Name, num(x.FFAIn))
		case in.Earth > 0 && x.Retention == 0:
			return "", "", fault.Invalid("earth", "%s uses no bleaching earth in this route.", x.Name)
		case in.ByKg > 0 && in.ByTank == 0:
			return "", "", fault.Invalid("by_tank", "Choose where the %s went.", x.byName())
		}
		x.Out, x.FFAOut, x.Earth, x.ByKg, x.ByFat = r3(in.Out), in.FFA, in.Earth, r3(in.ByKg), in.ByFat
		x.Done, x.By, x.At, x.ByTank = true, actor, now(), 0
		if in.ByKg > 0 {
			x.ByTank = in.ByTank
			if err := s.put(tx, actor, TankByProduct, 0, Move{TankID: in.ByTank, Kg: x.ByKg, Kind: MoveByProd, RefID: b.ID, Note: b.Number + " " + x.byName()}); err != nil {
				if f, ok := fault.As(err); ok {
					f.Field = "by_tank"
				}
				return "", "", err
			}
		}
		if b.next() < 0 {
			b.State, b.Tested = BatchTesting, false
		}
		return "finished stage", fmt.Sprintf("%d %s: %s kg in, %s kg out, FFA %s%%, by-product %s kg with %s%% fat", x.Seq, x.Name, num(x.In), num(x.Out), num(x.FFAOut), num(x.ByKg), num(x.ByFat)), nil
	})
}

func (x StageRule) byName() string {
	if x.ByProduct == "" {
		return "by-product"
	}
	return x.ByProduct
}

// UndoStage takes back the last finished stage, to correct a wrong figure.
func (s *Service) UndoStage(actor string, id int64, reason string) error {
	return s.onBatch(actor, id, func(tx *store.Tx, b *Batch) (string, string, error) {
		if b.State != BatchRunning && b.State != BatchTesting {
			return "", "", fault.Invalid("", "Batch %s is closed.", b.Number)
		}
		i := b.next()
		if i < 0 {
			i = len(b.Stages)
		}
		if i == 0 {
			return "", "", fault.Invalid("", "No stage is finished yet.")
		}
		x := b.Stages[i-1]
		if x.ByKg > 0 {
			if _, err := s.take(tx, actor, Move{TankID: x.ByTank, Kg: x.ByKg, Kind: MoveUndo, RefID: b.ID, Note: b.Number + " " + reason}); err != nil {
				return "", "", err
			}
		}
		b.Stages[i-1] = BatchStage{StageRule: x.StageRule}
		b.State, b.Tested, b.Cause = BatchRunning, false, ""
		return "took back stage", fmt.Sprintf("%d %s with %s kg out: %s", x.Seq, x.Name, num(x.Out), reason), nil
	})
}

// VoidBatch cancels a batch before its first stage. The crude goes back.
func (s *Service) VoidBatch(actor string, id int64, reason string) error {
	return s.onBatch(actor, id, func(tx *store.Tx, b *Batch) (string, string, error) {
		if b.State != BatchRunning || b.next() != 0 {
			return "", "", fault.Invalid("", "Only a batch without a finished stage can be cancelled.")
		}
		if err := s.put(tx, actor, TankCrude, b.OilID, Move{TankID: b.CrudeTank, Kg: b.Charge, FFA: b.ChargeFFA, MI: b.ChargeMI, Cost: b.Cost, Kind: MoveUncharge, RefID: b.ID, Note: b.Number}); err != nil {
			return "", "", err
		}
		b.State, b.Note, b.EndedAt, b.EndedBy = BatchVoid, reason, now(), actor
		return "cancelled", reason, nil
	})
}

// TestBatch records the laboratory result of the refined oil.
func (s *Service) TestBatch(actor string, id int64, ffa, pv, red, moist float64) error {
	return s.onBatch(actor, id, func(tx *store.Tx, b *Batch) (string, string, error) {
		if b.State != BatchTesting {
			return "", "", fault.Invalid("", "Batch %s is not waiting for a test.", b.Number)
		}
		b.LabFFA, b.LabPV, b.LabRed, b.LabMoist, b.Tested, b.TestedBy = ffa, pv, red, moist, true, actor
		return "tested", fmt.Sprintf("FFA %s%%, peroxide value %s, red %s, moisture %s%%", num(ffa), num(pv), num(red), num(moist)), nil
	})
}

// ExplainBatch stores the cause of a balance outside its limit.
func (s *Service) ExplainBatch(actor string, id int64, cause string) error {
	return s.onBatch(actor, id, func(_ *store.Tx, b *Batch) (string, string, error) {
		if b.State != BatchTesting || !Calculate(*b).OutsideLimit {
			return "", "", fault.Invalid("", "This batch needs no explanation.")
		}
		b.Cause = cause
		return "explained balance", cause, nil
	})
}

// Release pumps a good batch into a refined tank.
func (s *Service) Release(actor string, id, tank int64) error {
	return s.onBatch(actor, id, func(tx *store.Tx, b *Batch) (string, string, error) {
		if b.State != BatchTesting {
			return "", "", fault.Invalid("", "Batch %s is not waiting for release.", b.Number)
		}
		if !b.Tested {
			return "", "", fault.Invalid("", "Enter the laboratory result first.")
		}
		if b.TestedBy == actor {
			return "", "", fault.Invalid("", "You entered the laboratory result. Another person releases the batch.")
		}
		o, err := s.oils.Get(tx, b.OilID)
		if err != nil {
			return "", "", err
		}
		if bad := failures(*b, o); len(bad) > 0 {
			return "", "", fault.Invalid("", "%s Repeat a stage or pump the oil back to crude.", bad[0])
		}
		r := Calculate(*b)
		if r.OutsideLimit && b.Cause == "" {
			return "", "", fault.Invalid("", "%s kg are not accounted for, %s%% of the charge. Write down the cause first.", num(r.Unaccounted), num(r.UnaccountedPct()))
		}
		cost := b.Cost * b.Charge / r.Out
		if err := s.put(tx, actor, TankRefined, b.OilID, Move{TankID: tank, Kg: r.Out, FFA: b.LabFFA, MI: b.LabMoist, Cost: cost, Kind: MoveBatch, RefID: b.ID, Note: b.Number}); err != nil {
			return "", "", err
		}
		b.State, b.EndTank, b.EndedAt, b.EndedBy = BatchReleased, tank, now(), actor
		return "released", fmt.Sprintf("%s kg, yield %s%%, loss %s%%", num(r.Out), num(r.Yield()), num(r.LossPct())), nil
	})
}

// Repeat adds a finished stage once more at the end, for oil that failed.
// Its loss counts in the batch as well.
func (s *Service) Repeat(actor string, id int64, seq int64, reason string) error {
	return s.onBatch(actor, id, func(_ *store.Tx, b *Batch) (string, string, error) {
		if b.State != BatchTesting {
			return "", "", fault.Invalid("", "A stage is repeated when the batch is finished and tested.")
		}
		i := slices.IndexFunc(b.Stages, func(x BatchStage) bool { return int64(x.Seq) == seq })
		if i < 0 {
			return "", "", fault.Invalid("seq", "Choose a stage of this batch.")
		}
		if len(b.Stages) >= 20 {
			return "", "", fault.Invalid("", "This batch was repeated too often. Pump it back to crude.")
		}
		rule := b.Stages[i].StageRule
		rule.Seq = b.Stages[len(b.Stages)-1].Seq + 1
		b.Stages = append(b.Stages, BatchStage{StageRule: rule})
		b.State, b.Tested, b.Cause = BatchRunning, false, ""
		return "repeats stage", rule.Name + ": " + reason, nil
	})
}

// Recycle pumps a failed batch into a crude tank.
func (s *Service) Recycle(actor string, id, tank int64, reason string) error {
	return s.onBatch(actor, id, func(tx *store.Tx, b *Batch) (string, string, error) {
		if b.State != BatchTesting {
			return "", "", fault.Invalid("", "Finish the stages of batch %s first.", b.Number)
		}
		r := Calculate(*b)
		m := Move{TankID: tank, Kg: r.Out, FFA: r.FFA, Cost: b.Cost * b.Charge / r.Out, Kind: MoveRecycle, RefID: b.ID, Note: b.Number}
		if err := s.put(tx, actor, TankCrude, b.OilID, m); err != nil {
			return "", "", err
		}
		b.State, b.EndTank, b.Note, b.EndedAt, b.EndedBy = BatchRecycled, tank, reason, now(), actor
		return "pumped back to crude", num(r.Out) + " kg: " + reason, nil
	})
}

// BatchRow is a batch with its names and its balance.
type BatchRow struct {
	Batch
	Oil    Oil
	Route  Route
	Result BatchResult
}

// StageNow is the name of the stage that runs, or "".
func (r BatchRow) StageNow() string {
	if i := r.next(); i >= 0 && r.State == BatchRunning {
		return r.Stages[i].Name
	}
	return ""
}

func (s *Service) batchRow(tx *store.Tx, b Batch) BatchRow {
	r := BatchRow{Batch: b, Result: Calculate(b)}
	r.Oil, _ = s.oils.Get(tx, b.OilID)
	r.Route, _ = s.routes.Get(tx, b.RouteID)
	return r
}

func (s *Service) batchRows(tx *store.Tx, f Filter) []BatchRow {
	var out []BatchRow
	for _, b := range s.batches.List(tx, func(b Batch) bool {
		return (f.State == "" || b.State == f.State) && (f.OilID == 0 || b.OilID == f.OilID) && f.in(b.StartedAt) && f.finds(b.Number, b.Note)
	}) {
		out = append(out, s.batchRow(tx, b))
	}
	slices.Reverse(out)
	return out
}

// Batches lists batches, newest first.
func (s *Service) Batches(f Filter) ([]BatchRow, error) {
	var out []BatchRow
	err := s.db.View(func(tx *store.Tx) error { out = s.batchRows(tx, f); return nil })
	return out, err
}

// BatchPage is everything about one batch.
type BatchPage struct {
	BatchRow
	Crude, End Tank
	Failures   []string
	Sources    Trace // the crude it was made of
	Uses       Trace // the lots it went into
	History    []audit.Entry
}

// BatchDetail loads a batch page.
func (s *Service) BatchDetail(id int64) (BatchPage, error) {
	var v BatchPage
	err := s.db.View(func(tx *store.Tx) error {
		b, err := s.batches.Get(tx, id)
		if err != nil {
			return err
		}
		v.BatchRow = s.batchRow(tx, b)
		v.Crude, _ = s.tanks.Get(tx, b.CrudeTank)
		if b.EndTank != 0 {
			v.End, _ = s.tanks.Get(tx, b.EndTank)
		}
		if b.Tested {
			v.Failures = failures(b, v.Oil)
		}
		v.Sources, v.Uses = s.backFromBatch(tx, id), s.forwardFromBatch(tx, id)
		v.History = s.log.For(tx, "batch", id)
		return nil
	})
	return v, err
}

// BatchByNumber finds a batch for the API.
func (s *Service) BatchByNumber(number string) (Batch, error) {
	var b Batch
	err := s.db.View(func(tx *store.Tx) error {
		x, ok := s.batches.First(tx, func(x Batch) bool { return same(x.Number, number) })
		if !ok {
			return store.ErrNotFound
		}
		b = x
		return nil
	})
	return b, err
}
