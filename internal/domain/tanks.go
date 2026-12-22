package domain

import (
	"fmt"
	"slices"
	"sort"

	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/audit"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/fault"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/store"
)

// Stock is the content of a tank. FFA, MI and Cost are averages weighted by
// the kilograms that were mixed in the tank.
type Stock struct {
	Kg, FFA, MI, Cost float64
	Inflows           []Move // everything that came in since the tank was last empty
}

// Content works through the moves of one tank in the order they were booked.
//
//	average after an inflow = (kg × average + kg in × value in) ÷ (kg + kg in)
//
// An outflow or a stock count does not change the averages. When less than
// half a kilogram is left the tank counts as empty and its history starts again.
func Content(moves []Move) Stock {
	var s Stock
	for _, m := range moves {
		if m.Kg > 0 && m.Kind != MoveCount {
			total := s.Kg + m.Kg
			s.FFA = (s.Kg*s.FFA + m.Kg*m.FFA) / total
			s.MI = (s.Kg*s.MI + m.Kg*m.MI) / total
			s.Cost = (s.Kg*s.Cost + m.Kg*m.Cost) / total
			s.Inflows = append(s.Inflows, m)
		}
		s.Kg = r3(s.Kg + m.Kg)
		if s.Kg < emptyTank {
			left := s.Kg
			s = Stock{Kg: left}
		}
	}
	return s
}

func (s *Service) stock(tx *store.Tx, tank int64) Stock {
	return Content(s.moves.List(tx, func(m Move) bool { return m.TankID == tank }))
}

// put books oil into a tank after checking the oil and the free space.
func (s *Service) put(tx *store.Tx, actor string, kind string, oil int64, m Move) error {
	t, err := s.tanks.Get(tx, m.TankID)
	if err != nil {
		return fault.Invalid("tank_id", "Choose a tank.")
	}
	if !t.Active || t.Kind != kind || t.OilID != oil {
		return fault.Invalid("tank_id", "Tank %s is not in use for this product.", t.Code)
	}
	if have := s.stock(tx, t.ID).Kg; have+m.Kg > t.Capacity+weighingError {
		return fault.Invalid("tank_id", "Tank %s has space for %s kg only.", t.Code, num(t.Capacity-have))
	}
	return s.move(tx, actor, m)
}

// take books oil out of a tank and returns the content it had before.
func (s *Service) take(tx *store.Tx, actor string, m Move) (Stock, error) {
	t, err := s.tanks.Get(tx, m.TankID)
	if err != nil {
		return Stock{}, fault.Invalid("tank_id", "Choose a tank.")
	}
	have := s.stock(tx, t.ID)
	if m.Kg > have.Kg+weighingError {
		return have, fault.Invalid("kg", "Tank %s holds %s kg only.", t.Code, num(have.Kg))
	}
	m.Kg = -m.Kg
	return have, s.move(tx, actor, m)
}

func (s *Service) move(tx *store.Tx, actor string, m Move) error {
	m.At, m.By, m.Kg = now(), actor, r3(m.Kg)
	return s.moves.Insert(tx, &m)
}

// TankView is a tank with its content.
type TankView struct {
	Tank  Tank
	Oil   Oil
	Stock Stock
}

// Free is the space left.
func (v TankView) Free() float64 { return max(0, v.Tank.Capacity-v.Stock.Kg) }

// Level is the content in % of the capacity.
func (v TankView) Level() float64 { return min(100, max(0, share(v.Stock.Kg, v.Tank.Capacity))) }

// Litres is the content at 20 °C.
func (v TankView) Litres() float64 {
	if v.Oil.Density <= 0 {
		return 0
	}
	return v.Stock.Kg / v.Oil.Density
}

func (s *Service) tankViews(tx *store.Tx, keep func(Tank) bool) []TankView {
	byTank := map[int64][]Move{}
	for _, m := range s.moves.List(tx, nil) {
		byTank[m.TankID] = append(byTank[m.TankID], m)
	}
	var out []TankView
	for _, t := range s.tanks.List(tx, keep) {
		o, _ := s.oils.Get(tx, t.OilID)
		out = append(out, TankView{t, o, Content(byTank[t.ID])})
	}
	order := map[string]int{TankCrude: 0, TankRefined: 1, TankByProduct: 2}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Tank, out[j].Tank
		if a.Kind != b.Kind {
			return order[a.Kind] < order[b.Kind]
		}
		return a.Code < b.Code
	})
	return out
}

// Tanks lists tanks of a kind ("" = all) that are in use, or all of them.
func (s *Service) Tanks(kind string, activeOnly bool) ([]TankView, error) {
	var out []TankView
	err := s.db.View(func(tx *store.Tx) error {
		out = s.tankViews(tx, func(t Tank) bool { return (kind == "" || t.Kind == kind) && (t.Active || !activeOnly) })
		return nil
	})
	return out, err
}

// MoveRow is a move with the balance after it and a link to its cause.
type MoveRow struct {
	Move
	Balance float64
	Link    string
}

func linkOf(m Move) string {
	switch m.Kind {
	case MoveDelivery, MoveCorrect:
		return fmt.Sprintf("/deliveries/%d", m.RefID)
	case MoveCharge, MoveUncharge, MoveBatch, MoveRecycle, MoveByProd, MoveUndo:
		return fmt.Sprintf("/batches/%d", m.RefID)
	case MovePack:
		return fmt.Sprintf("/runs/%d", m.RefID)
	}
	return ""
}

// TankPage is everything about one tank.
type TankPage struct {
	TankView
	Moves   []MoveRow // newest first
	Counts  []Count
	History []audit.Entry
}

// TankDetail loads a tank page.
func (s *Service) TankDetail(id int64) (TankPage, error) {
	var v TankPage
	err := s.db.View(func(tx *store.Tx) error {
		if _, err := s.tanks.Get(tx, id); err != nil {
			return err
		}
		v.TankView = s.tankViews(tx, func(t Tank) bool { return t.ID == id })[0]
		sum := 0.0
		for _, m := range s.moves.List(tx, func(m Move) bool { return m.TankID == id }) {
			sum = r3(sum + m.Kg)
			v.Moves = append(v.Moves, MoveRow{m, sum, linkOf(m)})
		}
		slices.Reverse(v.Moves)
		v.Counts = s.counts.List(tx, func(c Count) bool { return c.TankID == id })
		slices.Reverse(v.Counts)
		v.History = s.log.For(tx, "tank", id)
		return nil
	})
	return v, err
}

// AddCount records a measured content. Litres with a temperature are turned
// into kilograms with the density at that temperature (byLitres). The book does not
// change before a manager posts the difference.
func (s *Service) AddCount(actor string, c Count, byLitres bool) error {
	return s.db.Update(func(tx *store.Tx) error {
		t, err := s.tanks.Get(tx, c.TankID)
		if err != nil {
			return err
		}
		if !byLitres {
			c.Litres, c.Temp = 0, 0
		} else {
			o, err := s.oils.Get(tx, t.OilID)
			if err != nil {
				return fault.Invalid("litres", "A by-product has no density here. Enter kilograms.")
			}
			d := o.DensityAt(c.Temp)
			if d <= 0 {
				return fault.Invalid("temp", "There is no density for this temperature.")
			}
			c.Measured = r3(c.Litres * d)
		}
		if c.Measured > t.Capacity {
			return fault.Invalid("measured", "%s kg is more than the tank can hold.", num(c.Measured))
		}
		if _, dup := s.counts.First(tx, func(x Count) bool { return x.TankID == t.ID && x.State == CountOpen }); dup {
			return fault.Invalid("", "Post or drop the open stock count of this tank first.")
		}
		c.At, c.By, c.State, c.Book = now(), actor, CountOpen, s.stock(tx, t.ID).Kg
		if err := s.counts.Insert(tx, &c); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "counted", "tank", t.ID, fmt.Sprintf("%s kg measured, %s kg in the book, difference %s kg", num(c.Measured), num(c.Book), num(c.Diff())))
	})
}

// CloseCount posts the difference of a count or drops the count, and
// returns the tank ID. A count is only valid while nothing else moved.
func (s *Service) CloseCount(actor string, id int64, post bool, reason string) (int64, error) {
	var tank int64
	err := s.db.Update(func(tx *store.Tx) error {
		c, err := s.counts.Get(tx, id)
		if err != nil {
			return err
		}
		tank = c.TankID
		if c.State != CountOpen {
			return fault.Invalid("", "This stock count is closed.")
		}
		action := "dropped count"
		c.State, c.Reason, c.ClosedBy = CountDropped, reason, actor
		if post {
			if book := s.stock(tx, tank).Kg; book != c.Book {
				return fault.Invalid("", "The tank moved since the count (book %s kg then, %s kg now). Drop this count and measure again.", num(c.Book), num(book))
			}
			action, c.State = "posted count", CountPosted
			if c.Diff() != 0 {
				if err := s.move(tx, actor, Move{TankID: tank, Kg: c.Diff(), Kind: MoveCount, RefID: c.ID, Note: reason}); err != nil {
					return err
				}
			}
		}
		if err := s.counts.Update(tx, &c); err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "tank", tank, fmt.Sprintf("%s kg: %s", num(c.Diff()), reason))
	})
	return tank, err
}

// Ship books refined oil or a by-product that leaves the site in bulk.
func (s *Service) Ship(actor string, tank int64, kg float64, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		t, err := s.tanks.Get(tx, tank)
		if err != nil {
			return err
		}
		if t.Kind == TankCrude {
			return fault.Invalid("", "Crude oil leaves its tank only into a refining batch.")
		}
		if _, err := s.take(tx, actor, Move{TankID: tank, Kg: kg, Kind: MoveShip, Note: note}); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "shipped", "tank", tank, fmt.Sprintf("%s kg, %s", num(kg), note))
	})
}
