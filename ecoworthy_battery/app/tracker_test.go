package main

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestIntegrate(t *testing.T) {
	// 100 W für eine Stunde = 100 Wh geladen
	if in, out := integrate(100, 100, time.Hour); !near(in, 100) || out != 0 {
		t.Fatalf("laden: %v %v", in, out)
	}
	// -50 W → -150 W über 1 h = 100 Wh entladen
	if in, out := integrate(-50, -150, time.Hour); in != 0 || !near(out, 100) {
		t.Fatalf("entladen: %v %v", in, out)
	}
	// +100 W → -100 W: Nulldurchgang nach 30 min, je 25 Wh
	if in, out := integrate(100, -100, time.Hour); !near(in, 25) || !near(out, 25) {
		t.Fatalf("Vorzeichenwechsel: %v %v", in, out)
	}
	if in, out := integrate(-100, 300, time.Hour); !near(in, 112.5) || !near(out, 12.5) {
		t.Fatalf("Vorzeichenwechsel 2: %v %v", in, out)
	}
}

func TestTracker(t *testing.T) {
	tr := newTracker(time.Minute)
	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	// 1 h lang alle 4 s mit 240 W laden
	for s := 0; s <= 3600; s += 4 {
		tr.add(Values{Power: 240, Current: 18}, t0.Add(time.Duration(s)*time.Second))
	}
	// Lücke von 10 min wird nicht überbrückt
	tr.add(Values{Power: -120, Current: -9}, t0.Add(70*time.Minute))
	tr.add(Values{Power: -120, Current: -9}, t0.Add(100*time.Minute)) // auch Lücke
	for s := 4; s <= 1800; s += 4 {
		tr.add(Values{Power: -120, Current: -9}, t0.Add(100*time.Minute+time.Duration(s)*time.Second))
	}
	v := Values{Capacity: 314, Remaining: 157}
	tr.apply(&v)
	if !near(v.EnergyIn, 0.24) || !near(v.EnergyOut, 0.06) {
		t.Fatalf("Zähler: %v / %v kWh", v.EnergyIn, v.EnergyOut)
	}
	// geglätteter Strom nach 30 min Entladen mit 9 A: nahe -9 A → 157 Ah / 9 A ≈ 1047 min
	if v.ChargeTime != nil || v.Runtime == nil || math.Abs(*v.Runtime-1047) > 5 {
		t.Fatalf("Restzeiten: %v %v", v.ChargeTime, v.Runtime)
	}
}

func TestRemainingTimes(t *testing.T) {
	c, r := remainingTimes(314, 113, 18)
	if c == nil || r != nil || *c != 670 { // 201 Ah / 18 A = 11,17 h
		t.Fatalf("laden: %v %v", c, r)
	}
	c, r = remainingTimes(314, 100, -10)
	if c != nil || r == nil || *r != 600 {
		t.Fatalf("entladen: %v %v", c, r)
	}
	if c, r = remainingTimes(314, 100, 0.2); c != nil || r != nil {
		t.Fatal("Ruhe muss nil liefern")
	}
}

func TestCounterStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "counters.json")
	a := newTracker(time.Minute)
	a.inWh, a.outWh = 1234.5, 67.8
	(&counterStore{path: path, trackers: map[string]*tracker{"c1060d2e3d7e": a}}).save()
	b := newTracker(time.Minute)
	(&counterStore{path: path, trackers: map[string]*tracker{"c1060d2e3d7e": b}}).load()
	if b.inWh != 1234.5 || b.outWh != 67.8 {
		t.Fatalf("geladen: %v %v", b.inWh, b.outWh)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("tmp-Datei übrig")
	}
}

func TestFullEmptyAt(t *testing.T) {
	now := time.Date(2026, 12, 4, 9, 10, 40, 0, time.FixedZone("CET", 3600))
	c := 90.0
	m := flatStateAt(Values{ChargeTime: &c}, now)
	if m["full_at"] != "2026-12-04T10:41:00+01:00" || m["empty_at"] != nil {
		t.Fatalf("laden: %v %v", m["full_at"], m["empty_at"])
	}
	r := 1047.0 // 17 h 27 min
	m = flatStateAt(Values{Runtime: &r}, now)
	if m["empty_at"] != "2026-12-05T02:38:00+01:00" || m["full_at"] != nil {
		t.Fatalf("entladen: %v %v", m["full_at"], m["empty_at"])
	}
}

// Realer Verlauf aus HA: SOC springt alle ~11 min um 1 % (3,14 Ah bei 17,2 A).
// „Voll um“ darf dabei nicht mehr minütlich weiterlaufen und dann zurückspringen.
func TestFullAtStable(t *testing.T) {
	tr := newTracker(10 * time.Minute)
	start := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	trueAh := 238.6 // genau an einer Stufengrenze (76 %)
	var first, lo, hi time.Time
	for s := 0; s <= 45*60; s += 30 {
		now := start.Add(time.Duration(s) * time.Second)
		if s > 0 {
			trueAh += 17.2 * 30 / 3600
		}
		soc := math.Floor(trueAh / 314 * 100)
		v := Values{Capacity: 314, SOC: soc, Remaining: round(soc*314/100, 1), Current: 17.2, Power: 17.2 * 26.8}
		tr.add(v, now)
		tr.apply(&v)
		full := now.Add(time.Duration(*v.ChargeTime * float64(time.Minute)))
		if s < 15*60 { // bis zur ersten Stufe ist die Lage innerhalb der Stufe unbekannt
			continue
		}
		if first.IsZero() {
			first, lo, hi = full, full, full
		}
		if full.Before(lo) {
			lo = full
		}
		if full.After(hi) {
			hi = full
		}
	}
	if hi.Sub(lo) > 2*time.Minute {
		t.Fatalf("Voll um schwankt um %v (%v … %v)", hi.Sub(lo), lo, hi)
	}
}

// Wie TestFullAtStable, aber beim Entladen („Leer um“) und für den Reihen-Pack (vollster/leerster Akku).
func TestEmptyAtStable(t *testing.T) {
	for _, cur := range []float64{-17.2, 17.2} {
		tr := newTracker(10 * time.Minute)
		start := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
		a, b := 200.0, 150.0 // wahre Ah der beiden Akkus
		var lo, hi time.Time
		for s := 0; s <= 60*60; s += 30 {
			now := start.Add(time.Duration(s) * time.Second)
			if s > 0 {
				a += cur * 30 / 3600
				b += cur * 30 / 3600
			}
			mk := func(ah float64) Values {
				soc := math.Floor(ah / 314 * 100)
				return Values{Capacity: 314, SOC: soc, Remaining: round(soc*314/100, 1), Current: cur, Power: cur * 13.4}
			}
			p := combine("series", []Values{mk(a), mk(b)})
			tr.add(p, now)
			tr.apply(&p)
			m := p.Runtime
			if cur > 0 {
				m = p.ChargeTime
			}
			at := now.Add(time.Duration(*m * float64(time.Minute)))
			if s < 15*60 {
				continue
			}
			if lo.IsZero() || at.Before(lo) {
				lo = at
			}
			if at.After(hi) {
				hi = at
			}
		}
		if hi.Sub(lo) > 2*time.Minute {
			t.Fatalf("Strom %v: Zeitpunkt schwankt um %v", cur, hi.Sub(lo))
		}
	}
}

// Vollzyklen: entnommene Ah ÷ Nennkapazität; Laden zählt nicht mit.
func TestFullCycles(t *testing.T) {
	tr := newTracker(time.Minute)
	t0 := time.Date(2026, 12, 11, 19, 0, 0, 0, time.UTC)
	// 1 h laden mit 10 A, dann 2 h entladen mit 78,5 A = 157 Ah = ½ Zyklus bei 314 Ah
	for s := 0; s <= 3600; s += 4 {
		tr.add(Values{Current: 10, Power: 133, Capacity: 314}, t0.Add(time.Duration(s)*time.Second))
	}
	for s := 3604; s <= 3*3600; s += 4 {
		tr.add(Values{Current: -78.5, Power: -1000, Capacity: 314}, t0.Add(time.Duration(s)*time.Second))
	}
	v := Values{}
	tr.apply(&v)
	// Der Übergang +10 → -78,5 A in den ersten 4 s zählt anteilig: ~0,08 Ah
	if v.FullCycles == nil || math.Abs(*v.FullCycles-0.5) > 0.005 {
		t.Fatalf("Vollzyklen = %v", v.FullCycles)
	}
}

// Alte Zählerstände (vor 1.4.0) ohne Ah werden beim ersten Messwert aus den kWh geschätzt.
func TestFullCyclesMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "counters.json")
	os.WriteFile(path, []byte(`{"df6a":{"in_wh":5853,"out_wh":8349}}`), 0o644)
	tr := newTracker(time.Minute)
	cs := &counterStore{path: path, trackers: map[string]*tracker{"df6a": tr}}
	cs.load()
	tr.add(Values{Current: 0, Capacity: 314, Cells: []float64{3.3, 3.3, 3.3, 3.3}}, time.Now())
	v := Values{Capacity: 314}
	tr.apply(&v)
	// 8,349 kWh / (4 × 3,26 V) = 640 Ah ≈ 2,04 Zyklen (gemessen: 2 × ~320 Ah)
	if v.FullCycles == nil || math.Abs(*v.FullCycles-2.04) > 0.01 {
		t.Fatalf("Vollzyklen nach Übernahme = %v", v.FullCycles)
	}
	cs.save()
	tr2 := newTracker(time.Minute)
	cs2 := &counterStore{path: path, trackers: map[string]*tracker{"df6a": tr2}}
	cs2.load()
	if tr2.migrateAh || tr2.migrateCy || math.Abs(tr2.outAh-tr.outAh) > 1e-9 || math.Abs(tr2.cycles-tr.cycles) > 1e-9 {
		t.Fatalf("Ah nicht gespeichert: %v / %v", tr2.outAh, tr2.migrateAh)
	}
}

// Ändert das BMS seine Kapazität (Kalibrierung, Alterung), zählt nur die Zukunft mit dem
// neuen Wert – der Zähler springt nicht und sinkt nie.
func TestFullCyclesCapacityChange(t *testing.T) {
	tr := newTracker(time.Minute)
	t0 := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	add := func(from, to time.Duration, capAh float64) {
		for s := from; s <= to; s += 4 * time.Second {
			tr.add(Values{Current: -31.4, Power: -400, Capacity: capAh}, t0.Add(s))
		}
	}
	add(0, 10*time.Hour, 314) // 314 Ah bei 314 Ah = 1 Zyklus
	v := Values{}
	tr.apply(&v)
	before := *v.FullCycles
	add(10*time.Hour+4*time.Second, 20*time.Hour, 157) // gealtert: 314 Ah bei 157 Ah = 2 Zyklen
	tr.apply(&v)
	if math.Abs(before-1) > 0.01 || math.Abs(*v.FullCycles-3) > 0.01 {
		t.Fatalf("Vollzyklen = %v → %v, erwartet 1 → 3", before, *v.FullCycles)
	}
}
