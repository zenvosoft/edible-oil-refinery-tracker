package domain

import (
	"encoding/csv"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/audit"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/fault"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/store"
)

// Net is the weight that was discharged. It is known after the second weighing.
func (d Delivery) Net() float64 {
	if d.Gross <= 0 || d.Tare <= 0 {
		return 0
	}
	return r3(d.Gross - d.Tare)
}

// Short is invoiced − net weight.
func (d Delivery) Short() float64 {
	if d.Net() == 0 {
		return 0
	}
	return r3(d.Invoiced - d.Net())
}

// ShortPct is the shortage in % of the invoiced weight.
func (d Delivery) ShortPct() float64 { return share(d.Short(), d.Invoiced) }

// Claim reports whether the shortage is more than a weighing difference.
func (d Delivery) Claim() bool { return d.ShortPct() > d.WeighTol }

// PayKg is the weight to pay: the invoiced weight, or the net weight when the
// shortage is above the tolerance.
func (d Delivery) PayKg() float64 {
	if d.Claim() {
		return d.Net()
	}
	return d.Invoiced
}

// DeductPct is the price deduction for quality:
// (FFA − basis) × deduction for each %, never below zero.
func (d Delivery) DeductPct() float64 {
	return min(100, max(0, d.FFA-d.BasisFFA)*d.Deduct)
}

// Payable is the amount to pay for the delivery.
func (d Delivery) Payable() float64 {
	return d.PayKg() / 1000 * d.Price * (1 - d.DeductPct()/100)
}

// Saved is the invoice amount that is not paid because of weight and quality.
func (d Delivery) Saved() float64 { return d.Invoiced/1000*d.Price - d.Payable() }

// Cost is the price of one tonne that really arrived.
func (d Delivery) Cost() float64 {
	if d.Net() == 0 {
		return 0
	}
	return d.Payable() / d.Net() * 1000
}

// cargoOK reports whether the previous cargo is on the list of the plant.
func cargoOK(set Settings, cargo string) bool {
	return slices.ContainsFunc(set.PrevCargoes, func(x string) bool { return same(x, cargo) })
}

// findings lists what speaks against a delivery. Hard findings cannot be
// overruled.
func findings(d Delivery, o Oil, set Settings) (soft, hard []string) {
	if !cargoOK(set, d.PrevCargo) {
		hard = append(hard, fmt.Sprintf("The previous cargo %q is not on the list of accepted cargoes.", d.PrevCargo))
	}
	if !d.SealsOK {
		soft = append(soft, "The seals are not intact or do not match the document.")
	}
	if d.Tested {
		if d.FFA > o.MaxFFA {
			soft = append(soft, fmt.Sprintf("FFA %s%% is above %s%%.", num(d.FFA), num(o.MaxFFA)))
		}
		if d.MI > o.MaxMI {
			soft = append(soft, fmt.Sprintf("Moisture and impurities %s%% are above %s%%.", num(d.MI), num(o.MaxMI)))
		}
		if o.MaxP > 0 && d.P > o.MaxP {
			soft = append(soft, fmt.Sprintf("Phosphorus %s mg/kg is above %s mg/kg.", num(d.P), num(o.MaxP)))
		}
	}
	return soft, hard
}

// Arrive registers a road tanker at the gate.
func (s *Service) Arrive(actor string, d Delivery) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		o, err := s.oils.Get(tx, d.OilID)
		if err != nil || !o.Active {
			return fault.Invalid("oil_id", "Choose an oil that is in use.")
		}
		if v, err := s.suppliers.Get(tx, d.SupplierID); err != nil || !v.Active {
			return fault.Invalid("supplier_id", "Choose an active supplier.")
		}
		if !(d.Invoiced > 0) {
			return fault.Invalid("invoiced", "Enter the invoiced weight.")
		}
		if x, dup := s.deliveries.First(tx, func(x Delivery) bool {
			return x.State != DeliveryRejected && x.SupplierID == d.SupplierID && same(x.Document, d.Document)
		}); dup {
			return fault.Invalid("document", "Document %s of this supplier is already registered as %s.", d.Document, x.Number)
		}
		d.Number = fmt.Sprintf("D-%04d", s.deliveries.Count(tx, nil)+1)
		d.State, d.ArrivedAt = DeliveryArrived, now()
		d.WeighTol, d.BasisFFA, d.Deduct = s.rules(tx).WeighTol, o.BasisFFA, o.Deduct
		if err := s.deliveries.Insert(tx, &d); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "registered", "delivery", d.ID, fmt.Sprintf("%s, vehicle %s, %s kg %s, previous cargo %s", d.Number, d.Vehicle, num(d.Invoiced), o.Code, d.PrevCargo))
	})
	return d.ID, err
}

// onDelivery changes one delivery inside a transaction.
func (s *Service) onDelivery(tx *store.Tx, actor string, id int64, do func(d *Delivery) (action, detail string, err error)) error {
	d, err := s.deliveries.Get(tx, id)
	if err != nil {
		return err
	}
	action, detail, err := do(&d)
	if err != nil {
		return err
	}
	if err := s.deliveries.Update(tx, &d); err != nil {
		return err
	}
	return s.log.Add(tx, actor, action, "delivery", id, detail)
}

func (s *Service) weigh(tx *store.Tx, actor string, id int64, tare bool, kg float64) error {
	return s.onDelivery(tx, actor, id, func(d *Delivery) (string, string, error) {
		if !(kg > 0) || kg > 200000 {
			return "", "", fault.Invalid("kg", "The weight must be between 0 and 200000 kg.")
		}
		if !tare {
			if d.State != DeliveryArrived {
				return "", "", fault.Invalid("", "%s cannot be weighed full any more.", d.Number)
			}
			d.Gross = kg
			return "weighed full", num(kg) + " kg", nil
		}
		if d.State != DeliveryAccepted {
			return "", "", fault.Invalid("", "%s is weighed empty after it was accepted and discharged.", d.Number)
		}
		if kg >= d.Gross {
			return "", "", fault.Invalid("kg", "The empty vehicle (%s kg) cannot weigh as much as the full one (%s kg).", num(kg), num(d.Gross))
		}
		d.Tare, d.State, d.DoneAt = kg, DeliveryDone, now()
		if err := s.put(tx, actor, TankCrude, d.OilID, Move{TankID: d.TankID, Kg: d.Net(), FFA: d.FFA, MI: d.MI, Cost: d.Cost(), Kind: MoveDelivery, RefID: d.ID, Note: d.Number}); err != nil {
			return "", "", err
		}
		return "weighed empty", fmt.Sprintf("%s kg, net %s kg, %s kg short", num(kg), num(d.Net()), num(d.Short())), nil
	})
}

// Weigh records the full weight on arrival or the empty weight after
// discharge. The empty weight puts the oil into the tank.
func (s *Service) Weigh(actor string, id int64, tare bool, kg float64) error {
	return s.db.Update(func(tx *store.Tx) error { return s.weigh(tx, actor, id, tare, kg) })
}

// Test records the laboratory result of the intake sample.
func (s *Service) Test(actor string, id int64, ffa, mi, p float64) error {
	return s.db.Update(func(tx *store.Tx) error {
		return s.onDelivery(tx, actor, id, func(d *Delivery) (string, string, error) {
			if d.State != DeliveryArrived {
				return "", "", fault.Invalid("", "The decision about %s is made. The result cannot change.", d.Number)
			}
			d.FFA, d.MI, d.P, d.Tested, d.TestedBy = ffa, mi, p, true, actor
			return "tested", fmt.Sprintf("FFA %s%%, moisture and impurities %s%%, phosphorus %s mg/kg", num(ffa), num(mi), num(p)), nil
		})
	})
}

// Accept lets the tanker discharge into a tank. manager tells whether the
// actor may accept with findings, which also needs a reason.
func (s *Service) Accept(actor string, manager bool, id, tank int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		return s.onDelivery(tx, actor, id, func(d *Delivery) (string, string, error) {
			switch {
			case d.State != DeliveryArrived:
				return "", "", fault.Invalid("", "The decision about %s is already made.", d.Number)
			case d.Gross == 0:
				return "", "", fault.Invalid("", "Weigh the full vehicle first.")
			case !d.Tested:
				return "", "", fault.Invalid("", "Enter the laboratory result first.")
			}
			o, err := s.oils.Get(tx, d.OilID)
			if err != nil {
				return "", "", err
			}
			soft, hard := findings(*d, o, s.rules(tx))
			if len(hard) > 0 {
				return "", "", fault.Invalid("", "%s Reject the delivery.", hard[0])
			}
			if len(soft) > 0 {
				if !manager {
					return "", "", fault.Denied("%s Only a production manager can accept it.", soft[0])
				}
				if reason == "" {
					return "", "", fault.Invalid("reason", "Write down why the delivery is accepted in spite of: %s", strings.Join(soft, " "))
				}
			}
			t, err := s.tanks.Get(tx, tank)
			if err != nil || !t.Active || t.Kind != TankCrude || t.OilID != d.OilID {
				return "", "", fault.Invalid("tank_id", "Choose a crude tank for %s.", o.Code)
			}
			free := t.Capacity - s.stock(tx, t.ID).Kg
			for _, x := range s.deliveries.List(tx, func(x Delivery) bool { return x.State == DeliveryAccepted && x.TankID == t.ID }) {
				free -= x.Invoiced
			}
			if d.Invoiced > free {
				return "", "", fault.Invalid("tank_id", "Tank %s has space for %s kg only, with vehicles that are discharging counted.", t.Code, num(max(0, free)))
			}
			d.State, d.TankID, d.Reason, d.DecidedBy = DeliveryAccepted, tank, reason, actor
			detail := "into " + t.Code
			if len(soft) > 0 {
				detail += ", in spite of: " + strings.Join(soft, " ") + " Reason: " + reason
			}
			return "accepted", detail, nil
		})
	})
}

// Reject sends a tanker away. It is possible until the oil is in the tank.
func (s *Service) Reject(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		return s.onDelivery(tx, actor, id, func(d *Delivery) (string, string, error) {
			if d.State != DeliveryArrived && d.State != DeliveryAccepted {
				return "", "", fault.Invalid("", "%s cannot be rejected any more.", d.Number)
			}
			d.State, d.Reason, d.DecidedBy, d.DoneAt = DeliveryRejected, reason, actor, now()
			return "rejected", reason, nil
		})
	})
}

// Correct changes the weighbridge weights of a finished delivery. The
// difference is booked into or out of the tank.
func (s *Service) Correct(actor string, id int64, gross, tare float64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		return s.onDelivery(tx, actor, id, func(d *Delivery) (string, string, error) {
			if d.State != DeliveryDone {
				return "", "", fault.Invalid("", "Only the weights of a finished delivery are corrected.")
			}
			if tare >= gross {
				return "", "", fault.Invalid("tare", "The empty vehicle cannot weigh as much as the full one.")
			}
			before := d.Net()
			detail := fmt.Sprintf("full %s to %s kg, empty %s to %s kg: %s", num(d.Gross), num(gross), num(d.Tare), num(tare), reason)
			d.Gross, d.Tare = gross, tare
			diff := r3(d.Net() - before)
			m := Move{TankID: d.TankID, Kg: diff, FFA: d.FFA, MI: d.MI, Cost: d.Cost(), Kind: MoveCorrect, RefID: d.ID, Note: d.Number + " " + reason}
			var err error
			switch {
			case diff > 0:
				err = s.put(tx, actor, TankCrude, d.OilID, m)
			case diff < 0:
				m.Kg = -diff
				_, err = s.take(tx, actor, m)
			}
			return "corrected weights", detail, err
		})
	})
}

// DeliveryRow is a delivery with the names around it.
type DeliveryRow struct {
	Delivery
	Oil      Oil
	Supplier Supplier
	Tank     Tank
}

// Filter limits lists and reports. Zero fields do not filter.
type Filter struct {
	State             string
	OilID, SupplierID int64
	Search            string
	From, To          time.Time // To is not included
}

func (f Filter) in(t time.Time) bool {
	return (f.From.IsZero() || !t.Before(f.From)) && (f.To.IsZero() || t.Before(f.To))
}

func (f Filter) finds(texts ...string) bool {
	q := strings.ToLower(f.Search)
	return q == "" || slices.ContainsFunc(texts, func(t string) bool { return strings.Contains(strings.ToLower(t), q) })
}

func (s *Service) deliveryRow(tx *store.Tx, d Delivery) DeliveryRow {
	r := DeliveryRow{Delivery: d}
	r.Oil, _ = s.oils.Get(tx, d.OilID)
	r.Supplier, _ = s.suppliers.Get(tx, d.SupplierID)
	if d.TankID != 0 {
		r.Tank, _ = s.tanks.Get(tx, d.TankID)
	}
	return r
}

func (s *Service) deliveryRows(tx *store.Tx, f Filter) []DeliveryRow {
	var out []DeliveryRow
	for _, d := range s.deliveries.List(tx, func(d Delivery) bool {
		return (f.State == "" || d.State == f.State) && (f.OilID == 0 || d.OilID == f.OilID) && (f.SupplierID == 0 || d.SupplierID == f.SupplierID) &&
			f.in(d.ArrivedAt) && f.finds(d.Number, d.Vehicle, d.Document)
	}) {
		out = append(out, s.deliveryRow(tx, d))
	}
	slices.Reverse(out)
	return out
}

// Deliveries lists deliveries, newest first.
func (s *Service) Deliveries(f Filter) ([]DeliveryRow, error) {
	var out []DeliveryRow
	err := s.db.View(func(tx *store.Tx) error { out = s.deliveryRows(tx, f); return nil })
	return out, err
}

// DeliveryPage is everything about one delivery.
type DeliveryPage struct {
	DeliveryRow
	Soft, Hard []string
	Trace      Trace
	History    []audit.Entry
}

// DeliveryDetail loads a delivery page with the batches and lots it went into.
func (s *Service) DeliveryDetail(id int64) (DeliveryPage, error) {
	var v DeliveryPage
	err := s.db.View(func(tx *store.Tx) error {
		d, err := s.deliveries.Get(tx, id)
		if err != nil {
			return err
		}
		v.DeliveryRow = s.deliveryRow(tx, d)
		if d.State == DeliveryArrived || d.State == DeliveryAccepted {
			v.Soft, v.Hard = findings(d, v.Oil, s.rules(tx))
		}
		v.Trace = s.forward(tx, id)
		v.History = s.log.For(tx, "delivery", id)
		return nil
	})
	return v, err
}

// DeliveryByNumber finds a delivery for the API and the import.
func (s *Service) DeliveryByNumber(number string) (Delivery, error) {
	var d Delivery
	err := s.db.View(func(tx *store.Tx) error {
		x, ok := s.deliveries.First(tx, func(x Delivery) bool { return same(x.Number, number) })
		if !ok {
			return store.ErrNotFound
		}
		d = x
		return nil
	})
	return d, err
}

// readCSV reads a table with a header. Semicolons with decimal commas are
// accepted, as many weighbridge programs write them.
func readCSV(text string, header ...string) ([][]string, bool, error) {
	text = strings.TrimPrefix(strings.TrimSpace(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)), "\ufeff")
	if text == "" {
		return nil, false, fault.Invalid("text", "Choose a file or paste the lines.")
	}
	first, _, _ := strings.Cut(text, "\n")
	r := csv.NewReader(strings.NewReader(text))
	r.TrimLeadingSpace = true
	comma := strings.Contains(first, ";")
	if comma {
		r.Comma = ';'
	}
	rows, err := r.ReadAll()
	if err != nil {
		return nil, false, fault.Invalid("text", "The file is not a valid table: %v", err)
	}
	if !slices.EqualFunc(rows[0], header, same) {
		return nil, false, fault.Invalid("text", "The first line must be: %s", strings.Join(header, ","))
	}
	return rows[1:], comma, nil
}

func parseNumber(v string, comma bool) (float64, error) {
	v = strings.TrimSpace(v)
	if comma {
		v = strings.ReplaceAll(v, ",", ".")
	}
	return strconv.ParseFloat(v, 64)
}

// ImportWeights books weighbridge tickets: delivery, full or empty, kg. All
// lines are booked, or none.
func (s *Service) ImportWeights(actor, text string) (int, error) {
	rows, comma, err := readCSV(text, "delivery", "weighing", "kg")
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, fault.Invalid("text", "The file has no lines after the header.")
	}
	err = s.db.Update(func(tx *store.Tx) error {
		for i, row := range rows {
			bad := func(format string, args ...any) error {
				return fault.Invalid("text", "Line %d: %s", i+2, fmt.Sprintf(format, args...))
			}
			d, ok := s.deliveries.First(tx, func(x Delivery) bool { return same(x.Number, row[0]) })
			if !ok {
				return bad("there is no delivery %s.", row[0])
			}
			kind := strings.ToLower(strings.TrimSpace(row[1]))
			if kind != "full" && kind != "empty" {
				return bad("the weighing must be full or empty.")
			}
			kg, err := parseNumber(row[2], comma)
			if err != nil {
				return bad("%q is not a weight.", row[2])
			}
			if err := s.weigh(tx, actor, d.ID, kind == "empty", kg); err != nil {
				if f, isFault := fault.As(err); isFault {
					return bad("%s", f.Message)
				}
				return err
			}
		}
		return nil
	})
	return len(rows), err
}
