package domain

import (
	"slices"
	"sort"

	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/store"
)

// Trace lists the records on the way from crude to pack, or back.
type Trace struct {
	Deliveries []DeliveryRow
	Batches    []BatchRow
	Runs       []RunRow
}

// Empty reports whether nothing was found.
func (t Trace) Empty() bool { return len(t.Deliveries)+len(t.Batches)+len(t.Runs) == 0 }

// sources returns the inflows that were in a tank just before a move. Oil in
// a tank mixes, so every inflow since the tank was last empty can be in it.
func (s *Service) sources(tx *store.Tx, tank, before int64) []Move {
	return Content(s.moves.List(tx, func(m Move) bool { return m.TankID == tank && (before == 0 || m.ID < before) })).Inflows
}

// moveOf finds the last move of a record of one kind, 0 if there is none.
func (s *Service) moveOf(tx *store.Tx, kind string, ref int64) int64 {
	var id int64
	for _, m := range s.moves.List(tx, func(m Move) bool { return m.Kind == kind && m.RefID == ref }) {
		id = m.ID
	}
	return id
}

// collect walks from the inflows of a tank back to the deliveries. seen
// stops the walk when a recycled batch leads to a tank again.
func (s *Service) collect(tx *store.Tx, in []Move, deliveries, seen map[int64]bool) {
	for _, m := range in {
		switch m.Kind {
		case MoveDelivery, MoveCorrect:
			deliveries[m.RefID] = true
		case MoveBatch, MoveRecycle, MoveUncharge:
			if seen[m.RefID] {
				continue
			}
			if m.Kind != MoveUncharge {
				seen[m.RefID] = true
			}
			b, err := s.batches.Get(tx, m.RefID)
			if err != nil {
				continue
			}
			s.collect(tx, s.sources(tx, b.CrudeTank, s.moveOf(tx, MoveCharge, b.ID)), deliveries, seen)
		}
	}
}

func (s *Service) backTrace(tx *store.Tx, in []Move, self int64) Trace {
	deliveries, seen := map[int64]bool{}, map[int64]bool{}
	if self != 0 {
		seen[self] = true
	}
	s.collect(tx, in, deliveries, seen)
	delete(seen, self)
	var t Trace
	for _, d := range s.deliveries.List(tx, func(d Delivery) bool { return deliveries[d.ID] }) {
		t.Deliveries = append(t.Deliveries, s.deliveryRow(tx, d))
	}
	for _, b := range s.batches.List(tx, func(b Batch) bool { return seen[b.ID] }) {
		t.Batches = append(t.Batches, s.batchRow(tx, b))
	}
	return t
}

func (s *Service) backFromBatch(tx *store.Tx, id int64) Trace {
	b, err := s.batches.Get(tx, id)
	if err != nil {
		return Trace{}
	}
	return s.backTrace(tx, s.sources(tx, b.CrudeTank, s.moveOf(tx, MoveCharge, id)), id)
}

func (s *Service) backFromRun(tx *store.Tx, r Run) Trace {
	if r.State == RunVoid {
		return Trace{}
	}
	return s.backTrace(tx, s.sources(tx, r.TankID, s.moveOf(tx, MovePack, r.ID)), 0)
}

// forward finds every batch and lot that can contain a delivery.
func (s *Service) forward(tx *store.Tx, delivery int64) Trace {
	var t Trace
	has := func(x Trace) bool {
		return slices.ContainsFunc(x.Deliveries, func(d DeliveryRow) bool { return d.ID == delivery })
	}
	for _, b := range s.batches.List(tx, func(b Batch) bool { return b.State != BatchVoid }) {
		if has(s.backFromBatch(tx, b.ID)) {
			t.Batches = append(t.Batches, s.batchRow(tx, b))
		}
	}
	for _, r := range s.runs.List(tx, func(r Run) bool { return r.State != RunVoid }) {
		if has(s.backFromRun(tx, r)) {
			t.Runs = append(t.Runs, s.runRow(tx, r))
		}
	}
	return t
}

func (s *Service) forwardFromBatch(tx *store.Tx, batch int64) Trace {
	var t Trace
	for _, r := range s.runs.List(tx, func(r Run) bool { return r.State != RunVoid }) {
		if slices.ContainsFunc(s.backFromRun(tx, r).Batches, func(b BatchRow) bool { return b.ID == batch }) {
			t.Runs = append(t.Runs, s.runRow(tx, r))
		}
	}
	return t
}

// Balance is the stock movement of one group of tanks in a period:
// opening + in − out = closing.
type Balance struct {
	Name, Kind       string
	Opening          float64
	In, Made, Back   float64 // deliveries; batches or by-products; recycled and cancelled
	Used, Shipped    float64 // charged or packed; shipped
	Counted, Closing float64
}

// StageSum adds up one stage of all batches of a period.
type StageSum struct {
	Name                         string
	Times                        int
	In, Loss, Expected, Fat      float64
	Earth, OverValue, FFARemoved float64
}

// LossPct is the loss in % of the oil that entered.
func (x StageSum) LossPct() float64 { return share(x.Loss, x.In) }

// ExpectedPct is the expected loss in %.
func (x StageSum) ExpectedPct() float64 { return share(x.Expected, x.In) }

// Over is the loss above the expected loss.
func (x StageSum) Over() float64 { return x.Loss - x.Expected }

// OilSum adds up the finished batches of one oil.
type OilSum struct {
	Oil                                    Oil
	Batches                                int
	Charge, Out, Loss, Expected, Unknown   float64
	FFAKg, Packed, PackLoss, Giveaway      float64
	Packs                                  int64
	Runs                                   int
	Litres, OverValue, PackUsed, PackValue float64
}

// Yield is the output in % of the charge.
func (x OilSum) Yield() float64 { return share(x.Out, x.Charge) }

// LossPct is the refining loss in % of the charge.
func (x OilSum) LossPct() float64 { return share(x.Loss, x.Charge) }

// FFA is the average FFA of the crude that was refined.
func (x OilSum) FFA() float64 { return share(x.FFAKg, x.Charge) }

// Factor is the refining factor: loss in % ÷ FFA in %.
func (x OilSum) Factor() float64 {
	if x.FFA() == 0 {
		return 0
	}
	return x.LossPct() / x.FFA()
}

// Over is the refining loss above the expected loss.
func (x OilSum) Over() float64 { return x.Loss - x.Expected }

// PackLossPct is the packing loss in % of the oil used in packing.
func (x OilSum) PackLossPct() float64 { return share(x.PackLoss, x.PackUsed) }

// Report is the loss report of a period.
type Report struct {
	Stages []StageSum
	Oils   []OilSum
}

// Losses adds up finished batches and packing runs that ended in the period.
// Released batches count with their output. Recycled batches count as well:
// their loss is real, and their oil goes through the refinery again.
func (s *Service) Losses(f Filter) (Report, error) {
	var rep Report
	err := s.db.View(func(tx *store.Tx) error {
		stages := map[string]*StageSum{}
		var names []string
		oils := map[int64]*OilSum{}
		oil := func(o Oil) *OilSum {
			if oils[o.ID] == nil {
				oils[o.ID] = &OilSum{Oil: o}
			}
			return oils[o.ID]
		}
		for _, b := range s.batches.List(tx, func(b Batch) bool {
			return (b.State == BatchReleased || b.State == BatchRecycled) && f.in(b.EndedAt) && (f.OilID == 0 || b.OilID == f.OilID)
		}) {
			v := s.batchRow(tx, b)
			o, r := oil(v.Oil), v.Result
			o.Batches++
			o.Charge += r.Charge
			o.Out += r.Out
			o.Loss += r.Loss
			o.Expected += r.Expected
			o.Unknown += r.Unaccounted
			o.OverValue += r.OverValue
			o.FFAKg += b.Charge * b.ChargeFFA / 100
			for _, x := range r.Stages {
				if stages[x.Name] == nil {
					stages[x.Name] = &StageSum{Name: x.Name}
					names = append(names, x.Name)
				}
				t := stages[x.Name]
				t.Times++
				t.In += x.In
				t.Loss += x.Loss
				t.Expected += x.Expected
				t.Fat += x.Fat
				t.Earth += x.Earth
				t.FFARemoved += x.In * max(0, x.FFAIn-x.FFAOut) / 100
				t.OverValue += x.Over() / 1000 * b.Cost
			}
		}
		for _, r := range s.runs.List(tx, func(r Run) bool { return r.State == RunDone && f.in(r.EndedAt) }) {
			v := s.runRow(tx, r)
			if f.OilID != 0 && v.Oil.ID != f.OilID {
				continue
			}
			o := oil(v.Oil)
			o.Runs++
			o.Packs += r.Packs
			o.PackUsed += r.Used
			o.Packed += v.Result.Packed
			o.Litres += v.Result.Litres
			o.PackLoss += v.Result.Loss
			o.Giveaway += v.Result.Giveaway
			o.PackValue += v.Result.Cost
		}
		for _, n := range names {
			rep.Stages = append(rep.Stages, *stages[n])
		}
		for _, o := range oils {
			rep.Oils = append(rep.Oils, *o)
		}
		sort.Slice(rep.Oils, func(i, j int) bool { return rep.Oils[i].Oil.Code < rep.Oils[j].Oil.Code })
		return nil
	})
	return rep, err
}

// Balances shows how the stock of every tank changed in a period.
func (s *Service) Balances(f Filter) ([]Balance, error) {
	var out []Balance
	err := s.db.View(func(tx *store.Tx) error {
		for _, t := range s.tankViews(tx, func(t Tank) bool { return f.OilID == 0 || t.OilID == f.OilID }) {
			b := Balance{Name: t.Tank.Label(), Kind: t.Tank.Kind}
			for _, m := range s.moves.List(tx, func(m Move) bool { return m.TankID == t.Tank.ID }) {
				if !f.To.IsZero() && !m.At.Before(f.To) {
					break
				}
				b.Closing = r3(b.Closing + m.Kg)
				if m.At.Before(f.From) {
					b.Opening = b.Closing
					continue
				}
				switch m.Kind {
				case MoveDelivery, MoveCorrect:
					b.In += m.Kg
				case MoveBatch, MoveByProd, MoveUndo:
					b.Made += m.Kg
				case MoveRecycle, MoveUncharge:
					b.Back += m.Kg
				case MoveCharge, MovePack:
					b.Used -= m.Kg
				case MoveShip:
					b.Shipped -= m.Kg
				case MoveCount:
					b.Counted += m.Kg
				}
			}
			out = append(out, b)
		}
		return nil
	})
	return out, err
}

// SupplierSum is the record of one supplier.
type SupplierSum struct {
	Supplier                               Supplier
	Deliveries, Rejected, Claims           int
	Invoiced, Net, ShortKg, FFAKg, MIKg    float64
	Paid, Saved, HighestFFA, HighestShortP float64
}

// ShortPct is the shortage in % of the invoiced weight.
func (x SupplierSum) ShortPct() float64 { return share(x.ShortKg, x.Invoiced) }

// FFA is the average FFA weighted by net weight.
func (x SupplierSum) FFA() float64 { return share(x.FFAKg, x.Net) }

// MI is the average of moisture and impurities weighted by net weight.
func (x SupplierSum) MI() float64 { return share(x.MIKg, x.Net) }

// SupplierRecord adds up the deliveries of every supplier in a period.
func (s *Service) SupplierRecord(f Filter) ([]SupplierSum, error) {
	var out []SupplierSum
	err := s.db.View(func(tx *store.Tx) error {
		for _, v := range s.suppliers.List(tx, nil) {
			x := SupplierSum{Supplier: v}
			for _, d := range s.deliveries.List(tx, func(d Delivery) bool { return d.SupplierID == v.ID && f.in(d.ArrivedAt) }) {
				x.Deliveries++
				if d.State == DeliveryRejected {
					x.Rejected++
				}
				if d.State != DeliveryDone {
					continue
				}
				x.Invoiced += d.Invoiced
				x.Net += d.Net()
				x.ShortKg += d.Short()
				x.FFAKg += d.Net() * d.FFA / 100
				x.MIKg += d.Net() * d.MI / 100
				x.Paid += d.Payable()
				x.Saved += d.Saved()
				x.HighestFFA = max(x.HighestFFA, d.FFA)
				x.HighestShortP = max(x.HighestShortP, d.ShortPct())
				if d.Claim() {
					x.Claims++
				}
			}
			out = append(out, x)
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Supplier.Code < out[j].Supplier.Code })
		return nil
	})
	return out, err
}

// Overview is the start page of the plant.
type Overview struct {
	Yard    []DeliveryRow // tankers on site
	Tanks   []TankView
	Batches []BatchRow // running or in test
	Runs    []RunRow   // running
	Counts  int        // stock counts to decide
	Month   Report
	Total   OilSum
}

// Today loads the start page. The figures are for the given period.
func (s *Service) Today(f Filter) (Overview, error) {
	var v Overview
	err := s.db.View(func(tx *store.Tx) error {
		for _, d := range s.deliveryRows(tx, Filter{}) {
			if d.State == DeliveryArrived || d.State == DeliveryAccepted {
				v.Yard = append(v.Yard, d)
			}
		}
		v.Tanks = s.tankViews(tx, func(t Tank) bool { return t.Active })
		for _, b := range s.batchRows(tx, Filter{}) {
			if b.State == BatchRunning || b.State == BatchTesting {
				v.Batches = append(v.Batches, b)
			}
		}
		v.Runs = s.runRows(tx, Filter{State: RunOpen})
		v.Counts = s.counts.Count(tx, func(c Count) bool { return c.State == CountOpen })
		return nil
	})
	if err != nil {
		return v, err
	}
	if v.Month, err = s.Losses(f); err != nil {
		return v, err
	}
	for _, o := range v.Month.Oils {
		v.Total.Batches += o.Batches
		v.Total.Charge += o.Charge
		v.Total.Out += o.Out
		v.Total.Loss += o.Loss
		v.Total.Expected += o.Expected
		v.Total.OverValue += o.OverValue
		v.Total.Packs += o.Packs
		v.Total.Packed += o.Packed
		v.Total.Litres += o.Litres
		v.Total.PackLoss += o.PackLoss
		v.Total.Giveaway += o.Giveaway
	}
	return v, nil
}
