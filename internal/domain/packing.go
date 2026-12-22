package domain

import (
	"fmt"
	"math"
	"slices"

	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/audit"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/fault"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/store"
)

// RunResult is the balance of a packing run.
type RunResult struct {
	Checks   int
	Mean     float64 // g, of the checked packs; the nominal content without checks
	Low      int     // checked packs below nominal − allowed shortage
	Packed   float64 // kg in good packs
	Litres   float64 // nominal litres in good packs
	Giveaway float64 // kg above the nominal content; negative = underfilled
	Loss     float64 // oil used − oil in good packs
	Cost     float64 // of loss and giveaway
}

// JudgeRun calculates a run:
//
//	oil in packs = good packs × mean net weight ÷ 1000
//	giveaway     = good packs × (mean − nominal) ÷ 1000
//	loss         = oil used − oil in packs
func JudgeRun(r Run, litres float64, checks []Check) RunResult {
	v := RunResult{Checks: len(checks), Mean: r.NominalG}
	if len(checks) > 0 {
		sum := 0.0
		for _, c := range checks {
			sum += c.NetG
			if c.NetG < r.NominalG-r.Under {
				v.Low++
			}
		}
		v.Mean = sum / float64(len(checks))
	}
	n := float64(r.Packs)
	v.Packed, v.Giveaway, v.Litres = n*v.Mean/1000, n*(v.Mean-r.NominalG)/1000, n*litres
	if r.State == RunDone {
		v.Loss = r.Used - v.Packed
		v.Cost = (v.Loss + max(0, v.Giveaway)) / 1000 * r.Cost
	}
	return v
}

// LossPct is the loss in % of the oil used.
func (v RunRow) LossPct() float64 { return share(v.Result.Loss, v.Used) }

// LowestG is the lightest pack that is accepted.
func (r Run) LowestG() float64 { return r.NominalG - r.Under }

// StartRun starts to fill a lot from a refined tank.
func (s *Service) StartRun(actor, lot string, pack, tank int64, line string) (int64, error) {
	r := Run{Lot: lot, PackID: pack, TankID: tank, Line: line, State: RunOpen, StartedAt: now()}
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.runs.First(tx, func(x Run) bool { return same(x.Lot, lot) }); dup {
			return fault.Invalid("lot", "Lot %s already exists.", lot)
		}
		p, err := s.packs.Get(tx, pack)
		if err != nil || !p.Active {
			return fault.Invalid("pack_id", "Choose a pack that is in use.")
		}
		o, err := s.oils.Get(tx, p.OilID)
		if err != nil {
			return fault.Invalid("pack_id", "The oil of this pack does not exist.")
		}
		t, err := s.tanks.Get(tx, tank)
		if err != nil || !t.Active || t.Kind != TankRefined || t.OilID != p.OilID {
			return fault.Invalid("tank_id", "Choose a refined tank with %s.", o.Code)
		}
		if s.stock(tx, tank).Kg < emptyTank {
			return fault.Invalid("tank_id", "Tank %s is empty.", t.Code)
		}
		if x, busy := s.runs.First(tx, func(x Run) bool { return x.State == RunOpen && same(x.Line, line) }); busy {
			return fault.Invalid("line", "Lot %s is still running on %s.", x.Lot, line)
		}
		r.NominalG, r.Under, r.Limit = p.Litres*o.Density*1000, p.Under, s.rules(tx).PackLimit
		r.BestBy = r.StartedAt.AddDate(0, int(p.Months), 0)
		if err := s.runs.Insert(tx, &r); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "started", "lot", r.ID, fmt.Sprintf("%s: %s from %s on %s, nominal %s g", lot, p.Code, t.Code, line, num(r.NominalG)))
	})
	return r.ID, err
}

// AddCheck records the net weight of one pack.
func (s *Service) AddCheck(actor string, id int64, net float64) (low bool, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		r, err := s.runs.Get(tx, id)
		if err != nil {
			return err
		}
		if r.State != RunOpen {
			return fault.Invalid("", "Lot %s is not running.", r.Lot)
		}
		if !(net > r.NominalG/2) || net > r.NominalG*1.5 {
			return fault.Invalid("net_g", "%s g cannot be the net weight of a pack with %s g. Take off the empty pack.", num(net), num(r.NominalG))
		}
		low = net < r.LowestG()
		if err := s.checks.Insert(tx, &Check{RunID: id, NetG: net, By: actor}); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "checked", "lot", id, num(net)+" g")
	})
	return low, err
}

// FinishRun books the oil used and the packs made.
func (s *Service) FinishRun(actor string, id int64, used float64, packs, rejects int64, cause string) error {
	return s.db.Update(func(tx *store.Tx) error {
		r, err := s.runs.Get(tx, id)
		if err != nil {
			return err
		}
		if r.State != RunOpen {
			return fault.Invalid("", "Lot %s is not running.", r.Lot)
		}
		p, err := s.packs.Get(tx, r.PackID)
		if err != nil {
			return err
		}
		if packs < 0 || rejects < 0 || packs > 1e8 {
			return fault.Invalid("packs", "Check the number of packs.")
		}
		have, err := s.take(tx, actor, Move{TankID: r.TankID, Kg: used, Kind: MovePack, RefID: r.ID, Note: r.Lot})
		if err != nil {
			if f, ok := fault.As(err); ok {
				f.Field = "used"
			}
			return err
		}
		r.Used, r.Packs, r.Rejects, r.Cause, r.Cost = r3(used), packs, rejects, cause, have.Cost
		r.State, r.EndedAt, r.EndedBy = RunDone, now(), actor
		v := JudgeRun(r, p.Litres, s.runChecks(tx, id))
		lossPct := share(v.Loss, r.Used)
		if lossPct < -r.Limit {
			return fault.Invalid("packs", "%d packs hold %s kg, but only %s kg were taken from the tank. Check the counter and the meter.", packs, num(v.Packed), num(used))
		}
		if lossPct > r.Limit && cause == "" {
			return fault.Invalid("cause", "%s kg or %s%% of the oil is not in good packs. The limit is %s%%. Write down the cause.", num(v.Loss), num(lossPct), num(r.Limit))
		}
		if err := s.runs.Update(tx, &r); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "finished", "lot", id, fmt.Sprintf("%d packs from %s kg, loss %s kg, giveaway %s kg", packs, num(used), num(v.Loss), num(v.Giveaway)))
	})
}

// VoidRun cancels a run that has not used oil.
func (s *Service) VoidRun(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		r, err := s.runs.Get(tx, id)
		if err != nil {
			return err
		}
		if r.State != RunOpen {
			return fault.Invalid("", "Lot %s is not running.", r.Lot)
		}
		r.State, r.Cause, r.EndedAt, r.EndedBy = RunVoid, reason, now(), actor
		if err := s.runs.Update(tx, &r); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "cancelled", "lot", id, reason)
	})
}

func (s *Service) runChecks(tx *store.Tx, id int64) []Check {
	return s.checks.List(tx, func(c Check) bool { return c.RunID == id })
}

// RunRow is a run with its names and its balance.
type RunRow struct {
	Run
	Pack   Pack
	Oil    Oil
	Tank   Tank
	Result RunResult
}

// Cases is the number of full cases.
func (r RunRow) Cases() int64 {
	if r.Pack.PerCase <= 0 {
		return 0
	}
	return r.Packs / r.Pack.PerCase
}

// Loose is the number of packs left over from full cases.
func (r RunRow) Loose() int64 {
	if r.Pack.PerCase <= 0 {
		return r.Packs
	}
	return r.Packs % r.Pack.PerCase
}

func (s *Service) runRow(tx *store.Tx, r Run) RunRow {
	v := RunRow{Run: r}
	v.Pack, _ = s.packs.Get(tx, r.PackID)
	v.Oil, _ = s.oils.Get(tx, v.Pack.OilID)
	v.Tank, _ = s.tanks.Get(tx, r.TankID)
	v.Result = JudgeRun(r, v.Pack.Litres, s.runChecks(tx, r.ID))
	return v
}

func (s *Service) runRows(tx *store.Tx, f Filter) []RunRow {
	var out []RunRow
	for _, r := range s.runs.List(tx, func(r Run) bool {
		return (f.State == "" || r.State == f.State) && f.in(r.StartedAt) && f.finds(r.Lot, r.Line)
	}) {
		if v := s.runRow(tx, r); f.OilID == 0 || v.Oil.ID == f.OilID {
			out = append(out, v)
		}
	}
	slices.Reverse(out)
	return out
}

// Runs lists packing runs, newest first.
func (s *Service) Runs(f Filter) ([]RunRow, error) {
	var out []RunRow
	err := s.db.View(func(tx *store.Tx) error { out = s.runRows(tx, f); return nil })
	return out, err
}

// RunPage is everything about one packing run.
type RunPage struct {
	RunRow
	Weights []Check
	Sources Trace
	History []audit.Entry
}

// Spread is the standard deviation of the checked packs in grams.
func (v RunPage) Spread() float64 {
	if len(v.Weights) < 2 {
		return 0
	}
	sum := 0.0
	for _, c := range v.Weights {
		sum += (c.NetG - v.Result.Mean) * (c.NetG - v.Result.Mean)
	}
	return math.Sqrt(sum / float64(len(v.Weights)-1))
}

// RunDetail loads a run page.
func (s *Service) RunDetail(id int64) (RunPage, error) {
	var v RunPage
	err := s.db.View(func(tx *store.Tx) error {
		r, err := s.runs.Get(tx, id)
		if err != nil {
			return err
		}
		v.RunRow, v.Weights = s.runRow(tx, r), s.runChecks(tx, id)
		v.Sources, v.History = s.backFromRun(tx, r), s.log.For(tx, "lot", id)
		return nil
	})
	return v, err
}

// RunByLot finds a run for the API.
func (s *Service) RunByLot(lot string) (Run, error) {
	var r Run
	err := s.db.View(func(tx *store.Tx) error {
		x, ok := s.runs.First(tx, func(x Run) bool { return same(x.Lot, lot) })
		if !ok {
			return store.ErrNotFound
		}
		r = x
		return nil
	})
	return r, err
}
