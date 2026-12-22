package domain

import (
	"fmt"
	"sort"
	"strings"

	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/audit"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/fault"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/store"
)

// Service is the entry point to all operations.
type Service struct {
	db         *store.DB
	log        *audit.Log
	settings   *store.Table[Settings, *Settings]
	oils       *store.Table[Oil, *Oil]
	suppliers  *store.Table[Supplier, *Supplier]
	tanks      *store.Table[Tank, *Tank]
	moves      *store.Table[Move, *Move]
	deliveries *store.Table[Delivery, *Delivery]
	routes     *store.Table[Route, *Route]
	stages     *store.Table[RouteStage, *RouteStage]
	batches    *store.Table[Batch, *Batch]
	packs      *store.Table[Pack, *Pack]
	runs       *store.Table[Run, *Run]
	checks     *store.Table[Check, *Check]
	counts     *store.Table[Count, *Count]
}

// New registers the tables.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db: db, log: log,
		settings:   store.NewTable[Settings](db, "settings"),
		oils:       store.NewTable[Oil](db, "oils"),
		suppliers:  store.NewTable[Supplier](db, "suppliers"),
		tanks:      store.NewTable[Tank](db, "tanks"),
		moves:      store.NewTable[Move](db, "moves"),
		deliveries: store.NewTable[Delivery](db, "deliveries"),
		routes:     store.NewTable[Route](db, "routes"),
		stages:     store.NewTable[RouteStage](db, "route_stages"),
		batches:    store.NewTable[Batch](db, "batches"),
		packs:      store.NewTable[Pack](db, "packs"),
		runs:       store.NewTable[Run](db, "runs"),
		checks:     store.NewTable[Check](db, "checks"),
		counts:     store.NewTable[Count](db, "counts"),
	}
}

func (s *Service) rules(tx *store.Tx) Settings {
	if v, ok := s.settings.First(tx, func(Settings) bool { return true }); ok {
		return v
	}
	return DefaultSettings()
}

// Settings returns the plant rules.
func (s *Service) Settings() (Settings, error) {
	var v Settings
	err := s.db.View(func(tx *store.Tx) error { v = s.rules(tx); return nil })
	return v, err
}

// SaveSettings replaces the plant rules. Deliveries, batches and runs that
// have started keep the limits they started with.
func (s *Service) SaveSettings(actor string, n Settings) error {
	return s.db.Update(func(tx *store.Tx) error {
		old, found := s.settings.First(tx, func(Settings) bool { return true })
		n.Meta = old.Meta
		err := error(nil)
		if found {
			err = s.settings.Update(tx, &n)
		} else {
			err = s.settings.Insert(tx, &n)
		}
		if err != nil {
			return err
		}
		return s.log.Add(tx, actor, "changed", "settings", n.ID, fmt.Sprintf("currency %s, weighing %s%%, balance %s%%, packing %s%%, previous cargoes: %s",
			n.Currency, num(n.WeighTol), num(n.BalanceLimit), num(n.PackLimit), strings.Join(n.PrevCargoes, ", ")))
	})
}

// save inserts or updates one master record whose key must be unique. allow
// sees the old record of a change and can refuse it.
func save[T any, P store.Row[T]](s *Service, actor, entity, label string, t *store.Table[T, P], v *T, key func(T) string, allow func(tx *store.Tx, old T) error) (int64, error) {
	meta := P(v).GetMeta()
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := t.First(tx, func(x T) bool { return P(&x).GetMeta().ID != meta.ID && same(key(x), key(*v)) }); dup {
			return fault.Invalid("code", "%s is already used.", key(*v))
		}
		action := "created"
		if meta.ID == 0 {
			if err := t.Insert(tx, v); err != nil {
				return err
			}
		} else {
			old, err := t.Get(tx, meta.ID)
			if err != nil {
				return err
			}
			if allow != nil {
				if err := allow(tx, old); err != nil {
					return err
				}
			}
			*meta, action = *P(&old).GetMeta(), "changed"
			if err := t.Update(tx, v); err != nil {
				return err
			}
		}
		return s.log.Add(tx, actor, action, entity, meta.ID, label)
	})
	return meta.ID, err
}

func state(active bool) string {
	if active {
		return "active"
	}
	return "inactive"
}

// SaveOil adds an oil when its ID is zero and changes it otherwise.
func (s *Service) SaveOil(actor string, o Oil) (int64, error) {
	if o.BasisFFA > o.MaxFFA {
		return 0, fault.Invalid("basis_ffa", "The FFA basis of the contract is above the highest FFA that is accepted.")
	}
	label := fmt.Sprintf("%s, density %s, crude FFA up to %s%%, refined FFA up to %s%%, %s", o.Label(), o.DensityText(), num(o.MaxFFA), num(o.SpecFFA), state(o.Active))
	return save(s, actor, "oil", label, s.oils, &o, func(x Oil) string { return x.Code }, nil)
}

// SaveSupplier adds or changes a supplier.
func (s *Service) SaveSupplier(actor string, v Supplier) (int64, error) {
	return save(s, actor, "supplier", v.Label()+", "+state(v.Active), s.suppliers, &v, func(x Supplier) string { return x.Code }, nil)
}

// SaveTank adds or changes a tank. A tank with content keeps its kind and oil.
func (s *Service) SaveTank(actor string, t Tank) (int64, error) {
	if t.Kind == TankByProduct {
		t.OilID = 0
	} else if t.OilID == 0 {
		return 0, fault.Invalid("oil_id", "Choose the oil this tank is for.")
	}
	return save(s, actor, "tank", fmt.Sprintf("%s, %s, %s kg, %s", t.Label(), t.Kind, num(t.Capacity), state(t.Active)), s.tanks, &t, func(x Tank) string { return x.Code },
		func(tx *store.Tx, old Tank) error {
			kg := s.stock(tx, old.ID).Kg
			if kg >= emptyTank && (old.Kind != t.Kind || old.OilID != t.OilID) {
				return fault.Invalid("oil_id", "The tank still holds %s kg. Empty it before it changes to another product.", num(kg))
			}
			if kg >= emptyTank && !t.Active {
				return fault.Invalid("active", "The tank still holds %s kg.", num(kg))
			}
			if kg > t.Capacity {
				return fault.Invalid("capacity", "The tank holds %s kg, more than this capacity.", num(kg))
			}
			return nil
		})
}

// SavePack adds or changes a pack.
func (s *Service) SavePack(actor string, p Pack) (int64, error) {
	return save(s, actor, "pack", fmt.Sprintf("%s, %s litres, %d in a case, %d months, %s", p.Label(), num(p.Litres), p.PerCase, p.Months, state(p.Active)), s.packs, &p, func(x Pack) string { return x.Code }, nil)
}

// SaveRoute adds or changes a refining route.
func (s *Service) SaveRoute(actor string, r Route) (int64, error) {
	return save(s, actor, "route", r.Name+", "+state(r.Active), s.routes, &r, func(x Route) string { return x.Name }, nil)
}

func ruleText(r StageRule) string {
	return fmt.Sprintf("%d %s: %s%% + %s × FFA removed + %s kg per 100 kg earth", r.Seq, r.Name, num(r.Fixed), num(r.Factor), num(r.Retention))
}

// SaveStage adds or changes a stage of a route. Batches that run keep theirs.
func (s *Service) SaveStage(actor string, x RouteStage) error {
	return s.db.Update(func(tx *store.Tx) error {
		if x.ID != 0 {
			old, err := s.stages.Get(tx, x.ID)
			if err != nil {
				return err
			}
			x.Meta, x.RouteID = old.Meta, old.RouteID
		}
		if _, err := s.routes.Get(tx, x.RouteID); err != nil {
			return err
		}
		if _, dup := s.stages.First(tx, func(o RouteStage) bool { return o.RouteID == x.RouteID && o.ID != x.ID && o.Seq == x.Seq }); dup {
			return fault.Invalid("seq", "Position %d is already used in this route.", x.Seq)
		}
		var err error
		action := "added stage"
		if x.ID == 0 {
			err = s.stages.Insert(tx, &x)
		} else {
			action, err = "changed stage", s.stages.Update(tx, &x)
		}
		if err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "route", x.RouteID, ruleText(x.StageRule))
	})
}

// RemoveStage deletes a stage from a route and returns the route ID.
func (s *Service) RemoveStage(actor string, id int64) (int64, error) {
	var route int64
	err := s.db.Update(func(tx *store.Tx) error {
		x, err := s.stages.Get(tx, id)
		if err != nil {
			return err
		}
		route = x.RouteID
		if err := s.stages.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "removed stage", "route", route, ruleText(x.StageRule))
	})
	return route, err
}

func (s *Service) routeStages(tx *store.Tx, route int64) []RouteStage {
	out := s.stages.List(tx, func(x RouteStage) bool { return x.RouteID == route })
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// RouteView is a route with its stages in order.
type RouteView struct {
	Route   Route
	Stages  []RouteStage
	History []audit.Entry
}

// Routes lists routes with their stages by name.
func (s *Service) Routes(activeOnly bool) ([]RouteView, error) {
	var out []RouteView
	err := s.db.View(func(tx *store.Tx) error {
		for _, r := range s.routes.List(tx, func(r Route) bool { return r.Active || !activeOnly }) {
			out = append(out, RouteView{Route: r, Stages: s.routeStages(tx, r.ID)})
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Route.Name < out[j].Route.Name })
	return out, err
}

// Route returns one route.
func (s *Service) Route(id int64) (RouteView, error) {
	var v RouteView
	err := s.db.View(func(tx *store.Tx) (err error) {
		if v.Route, err = s.routes.Get(tx, id); err != nil {
			return err
		}
		v.Stages, v.History = s.routeStages(tx, id), s.log.For(tx, "route", id)
		return nil
	})
	return v, err
}

// Stage returns one stage of a route.
func (s *Service) Stage(id int64) (RouteStage, error) { return one(s, s.stages, id) }

func list[T any, P store.Row[T]](s *Service, t *store.Table[T, P], keep func(T) bool, key func(T) string) ([]T, error) {
	var out []T
	err := s.db.View(func(tx *store.Tx) error { out = t.List(tx, keep); return nil })
	sort.SliceStable(out, func(i, j int) bool { return key(out[i]) < key(out[j]) })
	return out, err
}

func one[T any, P store.Row[T]](s *Service, t *store.Table[T, P], id int64) (T, error) {
	var v T
	err := s.db.View(func(tx *store.Tx) (err error) { v, err = t.Get(tx, id); return })
	return v, err
}

// Oils lists oils by code.
func (s *Service) Oils(activeOnly bool) ([]Oil, error) {
	return list(s, s.oils, func(o Oil) bool { return o.Active || !activeOnly }, func(o Oil) string { return o.Code })
}

// Oil returns one oil.
func (s *Service) Oil(id int64) (Oil, error) { return one(s, s.oils, id) }

// Suppliers lists suppliers by code.
func (s *Service) Suppliers(activeOnly bool) ([]Supplier, error) {
	return list(s, s.suppliers, func(v Supplier) bool { return v.Active || !activeOnly }, func(v Supplier) string { return v.Code })
}

// Supplier returns one supplier.
func (s *Service) Supplier(id int64) (Supplier, error) { return one(s, s.suppliers, id) }

// Tank returns one tank.
func (s *Service) Tank(id int64) (Tank, error) { return one(s, s.tanks, id) }

// Packs lists packs by code.
func (s *Service) Packs(activeOnly bool) ([]Pack, error) {
	return list(s, s.packs, func(p Pack) bool { return p.Active || !activeOnly }, func(p Pack) string { return p.Code })
}

// Pack returns one pack.
func (s *Service) Pack(id int64) (Pack, error) { return one(s, s.packs, id) }
