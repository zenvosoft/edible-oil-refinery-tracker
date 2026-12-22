package domain

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 0.005 }

func TestContentMixesAndForgets(t *testing.T) {
	moves := []Move{
		{Kg: 1000, FFA: 2, Cost: 900, Kind: MoveDelivery, RefID: 1},
		{Kg: -400, Kind: MoveCharge},
		{Kg: 600, FFA: 4, Cost: 1000, Kind: MoveDelivery, RefID: 2},
		{Kg: 10, Kind: MoveCount},
	}
	s := Content(moves)
	if !near(s.Kg, 1210) || !near(s.FFA, 3) || !near(s.Cost, 950) || len(s.Inflows) != 2 {
		t.Fatalf("got %+v", s)
	}
	s = Content(append(moves, Move{Kg: -1209.8, Kind: MoveCharge}, Move{Kg: 500, FFA: 1, Kind: MoveDelivery, RefID: 3}))
	if len(s.Inflows) != 1 || s.Inflows[0].RefID != 3 || !near(s.FFA, 1) || !near(s.Kg, 500.2) {
		t.Fatalf("an empty tank must start a new history: %+v", s)
	}
}

func TestDeliverySettlement(t *testing.T) {
	d := Delivery{Invoiced: 25000, Price: 1000, Gross: 40000, Tare: 15200, FFA: 2.5, WeighTol: 0.5, BasisFFA: 2, Deduct: 2}
	// 200 kg or 0.8% short: pay the net weight, less (2.5 − 2) × 2 = 1%
	if !d.Claim() || !near(d.PayKg(), 24800) || !near(d.DeductPct(), 1) || !near(d.Payable(), 24552) || !near(d.Saved(), 448) || !near(d.Cost(), 990) {
		t.Fatalf("claim %v pay %v deduct %v payable %v cost %v", d.Claim(), d.PayKg(), d.DeductPct(), d.Payable(), d.Cost())
	}
	d.Tare = 15100 // 100 kg or 0.4% short is a weighing difference
	if d.Claim() || !near(d.PayKg(), 25000) {
		t.Fatalf("a small difference must not be a claim")
	}
	if (Delivery{Invoiced: 100}).Cost() != 0 || (Delivery{}).ShortPct() != 0 {
		t.Fatal("a delivery without weights must not divide by zero")
	}
}

func TestBatchBalance(t *testing.T) {
	b := Batch{Charge: 20000, ChargeFFA: 2, ChargeMI: 0.2, Cost: 1000, Limit: 0.5, Stages: []BatchStage{
		{StageRule: StageRule{Seq: 1, Fixed: 0.3, Factor: 1.4}, Done: true, In: 20000, Out: 19350, FFAIn: 2, FFAOut: 0.1, ByKg: 1500, ByFat: 38},
		{StageRule: StageRule{Seq: 2, Fixed: 0.1, Retention: 25}, Done: true, In: 19350, Out: 19270, FFAIn: 0.1, FFAOut: 0.12, Earth: 200, ByKg: 260, ByFat: 20},
	}}
	r := Calculate(b)
	// stage 1: 20000 × 0.3% + 20000 × 1.9% × 1.4 = 592; stage 2: 19.35 + 50 = 69.35
	if !near(r.Stages[0].Expected, 592) || !near(r.Stages[1].Expected, 69.35) || !near(r.Loss, 730) || !near(r.Over(), 68.65) {
		t.Fatalf("got %+v", r)
	}
	// 730 − (570 + 52) fat − 40 moisture and impurities
	if !near(r.Unaccounted, 68) || r.OutsideLimit || !near(r.LossFactor, 1.825) || !near(r.OverValue, 68.65) || !near(r.Yield(), 96.35) {
		t.Fatalf("got %+v", r)
	}
	b.Limit = 0.3
	if !Calculate(b).OutsideLimit {
		t.Fatal("0.34% is outside 0.3%")
	}
	if r := Calculate(Batch{}); r.Complete || r.Yield() != 0 || r.LossFactor != 0 {
		t.Fatalf("an empty batch must give zeros: %+v", r)
	}
}

func TestRun(t *testing.T) {
	r := Run{State: RunDone, NominalG: 920, Under: 15, Used: 940, Packs: 1000, Cost: 1100}
	v := JudgeRun(r, 1, []Check{{NetG: 930}, {NetG: 926}, {NetG: 904}})
	if !near(v.Mean, 920) || v.Low != 1 || !near(v.Loss, 20) || !near(v.Giveaway, 0) || !near(v.Cost, 22) {
		t.Fatalf("got %+v", v)
	}
	if v = JudgeRun(r, 1, nil); !near(v.Mean, 920) || v.Checks != 0 {
		t.Fatalf("without checks the nominal weight counts: %+v", v)
	}
}

func TestDensity(t *testing.T) {
	o := Oil{Density: 0.92, Expansion: 0.0007}
	if got := o.DensityAt(40) * 10000; !near(got, 9060) {
		t.Fatalf("10000 L at 40 °C are %v kg", got)
	}
}
