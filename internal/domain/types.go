// Package domain holds the records and rules of an edible oil refinery:
// crude deliveries, tanks, refining batches and packing runs. All quantities
// of oil are kilograms, because litres change with temperature.
package domain

import (
	"math"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/store"
)

// Settings are the plant rules. There is one record.
type Settings struct {
	store.Meta
	Currency     string   `json:"currency"`
	WeighTol     float64  `json:"weigh_tol"`     // % of the invoiced weight that is accepted as weighing difference
	BalanceLimit float64  `json:"balance_limit"` // % of the charge that may stay unaccounted for
	PackLimit    float64  `json:"pack_limit"`    // % of the oil used that may be lost in packing
	PrevCargoes  []string `json:"prev_cargoes"`  // accepted previous cargoes of a road tanker
}

// DefaultSettings apply until the rules are saved for the first time. The
// list of previous cargoes starts empty on purpose: the site must enter its own.
func DefaultSettings() Settings {
	return Settings{Currency: "EUR", WeighTol: 0.5, BalanceLimit: 0.5, PackLimit: 1}
}

// Oil is one kind of oil with its limits as crude and as refined oil.
type Oil struct {
	store.Meta
	Code      string  `json:"code"`
	Name      string  `json:"name"`
	Density   float64 `json:"density"`    // kg per litre at 20 °C
	Expansion float64 `json:"expansion"`  // kg per litre lost with each °C
	MaxFFA    float64 `json:"max_ffa"`    // crude: highest free fatty acids, %
	MaxMI     float64 `json:"max_mi"`     // crude: highest moisture and impurities, %
	MaxP      float64 `json:"max_p"`      // crude: highest phosphorus, mg/kg; 0 = not tested
	BasisFFA  float64 `json:"basis_ffa"`  // contract: price is for this FFA
	Deduct    float64 `json:"deduct"`     // contract: % off the price for each % FFA above the basis
	SpecFFA   float64 `json:"spec_ffa"`   // refined: highest FFA, %
	SpecPV    float64 `json:"spec_pv"`    // refined: highest peroxide value, meq O2/kg
	SpecRed   float64 `json:"spec_red"`   // refined: highest red colour
	SpecMoist float64 `json:"spec_moist"` // refined: highest moisture, %
	Active    bool    `json:"active"`
}

// Label is the text for lists.
func (o Oil) Label() string { return o.Code + " " + o.Name }

// DensityAt gives kg per litre at a temperature: density at 20 °C −
// expansion × (temperature − 20).
func (o Oil) DensityAt(temp float64) float64 { return o.Density - o.Expansion*(temp-20) }

// DensityText and ExpansionText keep the decimals that lists would round away.
func (o Oil) DensityText() string   { return strconv.FormatFloat(o.Density, 'f', -1, 64) }
func (o Oil) ExpansionText() string { return strconv.FormatFloat(o.Expansion, 'f', -1, 64) }

// Supplier delivers crude oil.
type Supplier struct {
	store.Meta
	Code   string `json:"code"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// Label is the text for lists.
func (s Supplier) Label() string { return s.Code + " " + s.Name }

// Kinds of tanks.
const (
	TankCrude     = "crude"
	TankRefined   = "refined"
	TankByProduct = "byproduct"
)

// Tank stores oil or a by-product. Its content is the sum of its moves.
type Tank struct {
	store.Meta
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Kind     string  `json:"kind"`
	OilID    int64   `json:"oil_id"` // 0 for by-products
	Capacity float64 `json:"capacity"`
	Active   bool    `json:"active"`
}

// Label is the text for lists.
func (t Tank) Label() string { return t.Code + " " + t.Name }

// Kinds of tank moves.
const (
	MoveDelivery = "delivery"   // crude discharged
	MoveCorrect  = "correction" // corrected weighbridge weights of a delivery
	MoveCharge   = "charge"     // crude taken into a refining batch
	MoveUncharge = "charge back"
	MoveBatch    = "batch"      // refined oil from a released batch
	MoveRecycle  = "recycled"   // batch pumped back to crude
	MoveByProd   = "by-product" // by-product of a stage
	MoveUndo     = "stage undone"
	MovePack     = "packing"
	MoveShip     = "shipped"
	MoveCount    = "stock count"
)

// Move is one change of a tank. Moves are never edited or deleted.
type Move struct {
	store.Meta
	TankID int64     `json:"tank_id"`
	At     time.Time `json:"at"`
	Kg     float64   `json:"kg"` // negative = out of the tank
	FFA    float64   `json:"ffa"`
	MI     float64   `json:"mi"`
	Cost   float64   `json:"cost"` // per tonne
	Kind   string    `json:"kind"`
	RefID  int64     `json:"ref_id"`
	Note   string    `json:"note"`
	By     string    `json:"by"`
}

// Delivery states.
//
//	arrived  -> accepted -> done
//	arrived, accepted -> rejected
const (
	DeliveryArrived  = "arrived"
	DeliveryAccepted = "accepted"
	DeliveryDone     = "done"
	DeliveryRejected = "rejected"
)

// Delivery is one road tanker with crude oil.
type Delivery struct {
	store.Meta
	Number     string    `json:"number"`
	Vehicle    string    `json:"vehicle"`
	SupplierID int64     `json:"supplier_id"`
	OilID      int64     `json:"oil_id"`
	Document   string    `json:"document"`
	Invoiced   float64   `json:"invoiced"`
	Price      float64   `json:"price"` // per tonne
	PrevCargo  string    `json:"prev_cargo"`
	SealsOK    bool      `json:"seals_ok"`
	Gross      float64   `json:"gross"`
	Tare       float64   `json:"tare"`
	Tested     bool      `json:"tested"`
	FFA        float64   `json:"ffa"`
	MI         float64   `json:"mi"`
	P          float64   `json:"p"`
	TestedBy   string    `json:"tested_by"`
	State      string    `json:"state"`
	TankID     int64     `json:"tank_id"`
	Reason     string    `json:"reason"` // of a rejection or a concession
	WeighTol   float64   `json:"weigh_tol"`
	BasisFFA   float64   `json:"basis_ffa"`
	Deduct     float64   `json:"deduct"`
	ArrivedAt  time.Time `json:"arrived_at"`
	DoneAt     time.Time `json:"done_at"`
	DecidedBy  string    `json:"decided_by"`
}

// Route is a sequence of refining stages, for example physical refining.
type Route struct {
	store.Meta
	Name   string `json:"name"`
	Note   string `json:"note"`
	Active bool   `json:"active"`
}

// StageRule describes a stage and the loss that is normal in it.
type StageRule struct {
	Seq       int     `json:"seq"`
	Name      string  `json:"name"`
	ByProduct string  `json:"by_product"`
	Fixed     float64 `json:"fixed"`     // % of the oil that enters
	Factor    float64 `json:"factor"`    // kg lost for each kg of FFA removed
	Retention float64 `json:"retention"` // kg oil held by 100 kg of bleaching earth
}

// RouteStage is one stage of a route.
type RouteStage struct {
	store.Meta
	RouteID int64 `json:"route_id"`
	StageRule
}

// Batch states.
//
//	running -> testing -> released
//	testing -> running (a stage is repeated)
//	testing -> recycled
//	running -> void (before the first stage)
const (
	BatchRunning  = "running"
	BatchTesting  = "testing"
	BatchReleased = "released"
	BatchRecycled = "recycled"
	BatchVoid     = "void"
)

// BatchStage is a stage of a batch. The rule is a copy of the route.
type BatchStage struct {
	StageRule
	Done   bool      `json:"done"`
	In     float64   `json:"in"`
	Out    float64   `json:"out"`
	FFAIn  float64   `json:"ffa_in"`
	FFAOut float64   `json:"ffa_out"`
	Earth  float64   `json:"earth"`
	ByKg   float64   `json:"by_kg"`
	ByFat  float64   `json:"by_fat"` // % fat in the by-product
	ByTank int64     `json:"by_tank"`
	By     string    `json:"by"`
	At     time.Time `json:"at"`
}

// Batch is crude oil on its way through the refinery.
type Batch struct {
	store.Meta
	Number    string       `json:"number"`
	RouteID   int64        `json:"route_id"`
	OilID     int64        `json:"oil_id"`
	CrudeTank int64        `json:"crude_tank"`
	EndTank   int64        `json:"end_tank"`
	State     string       `json:"state"`
	Charge    float64      `json:"charge"`
	ChargeFFA float64      `json:"charge_ffa"`
	ChargeMI  float64      `json:"charge_mi"`
	Cost      float64      `json:"cost"` // of the crude, per tonne
	Limit     float64      `json:"limit"`
	Stages    []BatchStage `json:"stages"`
	Tested    bool         `json:"tested"`
	LabFFA    float64      `json:"lab_ffa"`
	LabPV     float64      `json:"lab_pv"`
	LabRed    float64      `json:"lab_red"`
	LabMoist  float64      `json:"lab_moist"`
	TestedBy  string       `json:"tested_by"`
	Cause     string       `json:"cause"` // of a balance that does not add up
	Note      string       `json:"note"`
	StartedAt time.Time    `json:"started_at"`
	EndedAt   time.Time    `json:"ended_at"`
	EndedBy   string       `json:"ended_by"`
}

// Pack is an article that is filled from a refined tank.
type Pack struct {
	store.Meta
	Code    string  `json:"code"`
	Name    string  `json:"name"`
	OilID   int64   `json:"oil_id"`
	Litres  float64 `json:"litres"`
	PerCase int64   `json:"per_case"`
	Under   float64 `json:"under"` // g a single pack may be below nominal
	Months  int64   `json:"months"`
	Active  bool    `json:"active"`
}

// Label is the text for lists.
func (p Pack) Label() string { return p.Code + " " + p.Name }

// Packing run states.
const (
	RunOpen = "running"
	RunDone = "done"
	RunVoid = "void"
)

// Run is one lot of filled packs from one refined tank.
type Run struct {
	store.Meta
	Lot       string    `json:"lot"`
	PackID    int64     `json:"pack_id"`
	TankID    int64     `json:"tank_id"`
	Line      string    `json:"line"`
	State     string    `json:"state"`
	NominalG  float64   `json:"nominal_g"` // litres × density at 20 °C
	Under     float64   `json:"under"`
	Limit     float64   `json:"limit"`
	Used      float64   `json:"used"` // kg from the tank
	Packs     int64     `json:"packs"`
	Rejects   int64     `json:"rejects"`
	Cause     string    `json:"cause"`
	Cost      float64   `json:"cost"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
	BestBy    time.Time `json:"best_by"`
	EndedBy   string    `json:"ended_by"`
}

// Check is the net weight of one pack taken from the line.
type Check struct {
	store.Meta
	RunID int64   `json:"run_id"`
	NetG  float64 `json:"net_g"`
	By    string  `json:"by"`
}

// Stock count states.
const (
	CountOpen    = "open"
	CountPosted  = "posted"
	CountDropped = "dropped"
)

const (
	emptyTank     = 0.5 // kg; below this a tank counts as empty and its history ends
	weighingError = 0.001
)

// Count compares a measured tank content with the book.
type Count struct {
	store.Meta
	TankID   int64     `json:"tank_id"`
	At       time.Time `json:"at"`
	Litres   float64   `json:"litres"`
	Temp     float64   `json:"temp"`
	Measured float64   `json:"measured"`
	Book     float64   `json:"book"`
	State    string    `json:"state"`
	Reason   string    `json:"reason"`
	By       string    `json:"by"`
	ClosedBy string    `json:"closed_by"`
}

// Diff is measured − book.
func (c Count) Diff() float64 { return r3(c.Measured - c.Book) }

func now() time.Time { return time.Now().UTC().Truncate(time.Second) }

func r3(v float64) float64 { return math.Round(v*1000) / 1000 }

// num prints a figure with at most two decimals for messages.
func num(v float64) string {
	return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64)
}

// share is part ÷ whole × 100, and 0 for an empty whole.
func share(part, whole float64) float64 {
	if whole == 0 {
		return 0
	}
	return part / whole * 100
}

func same(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }
