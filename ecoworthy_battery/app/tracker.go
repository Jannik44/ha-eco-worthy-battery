package main

// Vom Add-on berechnete Werte, die das BMS nicht liefert:
//   - Energiezähler „geladen“ / „entladen“: Integration der Leistung über die Zeit
//   - Restladezeit / Restlaufzeit: aus Restkapazität und geglättetem Strom
//   - Vollzyklen: jede entnommene Ah ÷ die zu diesem Zeitpunkt gültige Kapazität
//     (das BMS liefert keinen Zyklenzähler; seine Kapazität ändert sich durch Kalibrierung und Alterung)

import (
	"encoding/json"
	"log"
	"math"
	"os"
	"sync"
	"time"
)

const (
	// Zeitkonstante für die Glättung des Stroms (Restzeiten springen sonst bei jeder Lastspitze)
	currentTau = 5 * time.Minute
	// Unterhalb dieses (geglätteten) Stroms gilt der Akku als in Ruhe: keine Restzeit
	minCurrent = 0.5
	// Mittlere Zellspannung beim Entladen (LiFePO4, gemessen: 4,16 kWh / 319 Ah / 4 Zellen ≈ 3,26 V).
	// Nur für die einmalige Übernahme alter Zählerstände, die noch keine Ah enthalten.
	migrateCellVoltage = 3.26
)

type tracker struct {
	mu        sync.Mutex
	maxGap    time.Duration // größere Lücken werden nicht überbrückt
	last      time.Time
	lastPower float64
	inWh      float64
	outWh     float64
	outAh     float64 // insgesamt entnommene Ah (für die Vollzyklen)
	migrateAh bool    // alter Zählerstand ohne Ah: beim ersten Messwert aus outWh schätzen
	cycles    float64 // Vollzyklen, laufend mit der jeweils gültigen Kapazität aufaddiert
	migrateCy bool    // alter Zählerstand ohne Zyklen: beim ersten Messwert aus outAh schätzen
	ema       float64 // geglätteter Strom in A
	hasEMA    bool
	lastCur   float64
	rem       socInterp // Restkapazität (leerster Akku)
	full      socInterp // Restkapazität des vollsten Akkus (Reihen-Pack)
}

// socInterp verfeinert die Restkapazität zwischen den SOC-Stufen.
// Das BMS meldet den SOC nur in ganzen Prozent (bei 314 Ah = 3,14 Ah pro Stufe). Ohne
// Verfeinerung bliebe die Restladezeit ~11 min lang stehen und „Voll um“ würde jede Minute
// eine Minute später, bis die nächste Stufe es wieder zurückspringen lässt (Sägezahn).
// Zwischen den Stufen wird deshalb der gemessene Strom aufintegriert (Coulomb-Zählung);
// bei jedem Stufenwechsel wird auf den BMS-Wert neu ausgerichtet.
type socInterp struct {
	base, est float64 // letzter BMS-Wert, verfeinerter Wert (Ah)
	has       bool
}

func (s *socInterp) update(rem, capAh, dAh float64) {
	switch {
	case !s.has:
		// Lage innerhalb der Stufe unbekannt: Mitte annehmen (bis zur ersten Stufe ±½ %)
		s.base, s.est, s.has = rem, rem+capAh/200, true
	case rem != s.base:
		// Stufenwechsel = Grenze überschritten. Das BMS schneidet ab: beim Laden
		// liegt die Grenze beim neuen, beim Entladen beim alten Wert.
		s.est = math.Max(rem, s.base)
		s.base = rem
	default:
		s.est += dAh
	}
	step := capAh / 100
	s.est = math.Min(math.Max(s.est, rem-step), rem+step)
}

func newTracker(maxGap time.Duration) *tracker { return &tracker{maxGap: maxGap} }

// add verarbeitet einen neuen Messwert.
func (t *tracker) add(v Values, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.migrateAh && len(v.Cells) > 0 {
		t.outAh = t.outWh / (migrateCellVoltage * float64(len(v.Cells)))
		t.migrateAh = false
		log.Printf("Vollzyklen: %.0f Ah entnommen (aus %.3f kWh geschätzt)", t.outAh, t.outWh/1000)
	}
	if t.migrateCy && !t.migrateAh && v.Capacity > 0 {
		t.cycles = t.outAh / v.Capacity
		t.migrateCy = false
		log.Printf("Vollzyklen: %.2f (aus %.0f Ah ÷ %.2f Ah übernommen)", t.cycles, t.outAh, v.Capacity)
	}
	dt := now.Sub(t.last)
	dAh := 0.0
	switch {
	case !t.hasEMA || t.last.IsZero():
		t.ema, t.hasEMA = v.Current, true
	case dt <= 0:
		return
	case dt > t.maxGap:
		// Lücke (Akku nicht erreichbar): nicht schätzen, Glättung neu beginnen
		t.ema = v.Current
	default:
		in, out := integrate(t.lastPower, v.Power, dt)
		t.inWh += in
		t.outWh += out
		alpha := 1 - math.Exp(-dt.Seconds()/currentTau.Seconds())
		t.ema += alpha * (v.Current - t.ema)
		dAh = (t.lastCur + v.Current) / 2 * dt.Hours()
		_, outAh := integrate(t.lastCur, v.Current, dt)
		t.outAh += outAh
		if v.Capacity > 0 {
			t.cycles += outAh / v.Capacity
		}
	}
	t.rem.update(v.Remaining, v.Capacity, dAh)
	if v.remainingFullest > 0 {
		t.full.update(v.remainingFullest, v.Capacity, dAh)
	}
	t.last, t.lastPower, t.lastCur = now, v.Power, v.Current
}

// integrate liefert die Energie (Wh) zwischen zwei Leistungswerten (Trapezregel),
// bzw. mit Strömen statt Leistungen die Ladung (Ah),
// aufgeteilt in geladen (P > 0) und entladen (P < 0). Bei einem Vorzeichenwechsel
// wird am Nulldurchgang geteilt.
func integrate(p0, p1 float64, dt time.Duration) (inWh, outWh float64) {
	h := dt.Hours()
	switch {
	case p0 >= 0 && p1 >= 0:
		return (p0 + p1) / 2 * h, 0
	case p0 <= 0 && p1 <= 0:
		return 0, -(p0 + p1) / 2 * h
	}
	f := p0 / (p0 - p1) // Anteil bis zum Nulldurchgang
	a, b := p0/2*f*h, p1/2*(1-f)*h
	if a > 0 {
		return a, -b
	}
	return b, -a
}

// apply trägt Energiezähler und Restzeiten in v ein.
func (t *tracker) apply(v *Values) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v.EnergyIn = round(t.inWh/1000, 4)
	v.EnergyOut = round(t.outWh/1000, 4)
	if !t.migrateCy {
		c := round(t.cycles, 2)
		v.FullCycles = &c
	}
	w := *v
	if t.rem.has && t.rem.base == w.Remaining {
		w.Remaining = t.rem.est
	}
	if t.full.has && t.full.base == w.remainingFullest && w.remainingFullest > 0 {
		w.remainingFullest = t.full.est
	}
	v.ChargeTime, v.Runtime = packAwareTimes(w, t.ema)
}

// packAwareTimes: Restladezeit bis der vollste Akku voll ist, Restlaufzeit bis der leerste leer ist.
func packAwareTimes(v Values, current float64) (charge, run *float64) {
	charge, run = remainingTimes(v.Capacity, v.Remaining, current)
	if v.remainingFullest > 0 && charge != nil {
		charge, _ = remainingTimes(v.Capacity, v.remainingFullest, current)
	}
	return
}

// remainingTimes berechnet die Minuten bis voll (Laden) bzw. bis leer (Entladen).
// Bei LiFePO4 sinkt der Ladestrom kurz vor voll; die Restladezeit ist dann zu kurz geschätzt.
func remainingTimes(capAh, remAh, current float64) (charge, run *float64) {
	switch {
	case current >= minCurrent:
		m := math.Round(math.Max(capAh-remAh, 0) / current * 60)
		charge = &m
	case current <= -minCurrent:
		m := math.Round(remAh / -current * 60)
		run = &m
	}
	return
}

// ---------------------------------------------------------------- Zählerstände sichern

type savedCounter struct {
	InWh  float64 `json:"in_wh"`
	OutWh float64 `json:"out_wh"`
	// fehlt bei Zählerständen vor 1.4.0 → wird aus OutWh geschätzt
	OutAh *float64 `json:"out_ah,omitempty"`
	// fehlt bei Zählerständen vor 1.4.2 → wird aus OutAh geschätzt
	Cycles *float64 `json:"cycles,omitempty"`
}

// counterStore hält die Energiezähler über Neustarts hinweg (Datei in /data).
type counterStore struct {
	path     string
	trackers map[string]*tracker
}

func (cs *counterStore) load() {
	data, err := os.ReadFile(cs.path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("Zählerstände nicht lesbar (%v) – beginne bei 0", err)
		}
		return
	}
	var saved map[string]savedCounter
	if err := json.Unmarshal(data, &saved); err != nil {
		log.Printf("Zählerstände ungültig (%v) – beginne bei 0", err)
		return
	}
	for id, t := range cs.trackers {
		if s, ok := saved[id]; ok {
			t.inWh, t.outWh = s.InWh, s.OutWh
			if s.OutAh != nil {
				t.outAh = *s.OutAh
			} else {
				t.migrateAh = s.OutWh > 0
			}
			if s.Cycles != nil {
				t.cycles = *s.Cycles
			} else {
				t.migrateCy = s.OutWh > 0
			}
			log.Printf("Zählerstand %s: %.3f kWh geladen, %.3f kWh entladen", id, s.InWh/1000, s.OutWh/1000)
		}
	}
}

func (cs *counterStore) save() {
	if cs.path == "" {
		return
	}
	saved := map[string]savedCounter{}
	// bereits gespeicherte Akkus behalten, die gerade nicht konfiguriert sind
	if data, err := os.ReadFile(cs.path); err == nil {
		json.Unmarshal(data, &saved)
	}
	for id, t := range cs.trackers {
		t.mu.Lock()
		sc := savedCounter{InWh: t.inWh, OutWh: t.outWh}
		if !t.migrateAh {
			ah := t.outAh
			sc.OutAh = &ah
		}
		if !t.migrateCy {
			cy := t.cycles
			sc.Cycles = &cy
		}
		saved[id] = sc
		t.mu.Unlock()
	}
	data, _ := json.MarshalIndent(saved, "", "  ")
	tmp := cs.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		log.Printf("Zählerstände nicht gespeichert: %v", err)
		return
	}
	if err := os.Rename(tmp, cs.path); err != nil {
		log.Printf("Zählerstände nicht gespeichert: %v", err)
	}
}
