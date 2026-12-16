package main

import "math"

// combine fasst mehrere Akkus zu einem Pack zusammen.
//
//	series:   Spannungen addieren sich, Strom fließt durch alle, der schwächste Akku begrenzt
//	parallel: Spannung gleich, Ströme und Kapazitäten addieren sich
func combine(mode string, vs []Values) Values {
	var p Values
	n := float64(len(vs))
	p.SOC, p.SOH, p.Remaining, p.Capacity = math.Inf(1), math.Inf(1), math.Inf(1), math.Inf(1)
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, v := range vs {
		p.Power += v.Power
		p.Energy += v.Energy
		p.SOH = math.Min(p.SOH, v.SOH)
		if v.Problem != 0 && p.Problem == 0 {
			p.Problem = v.Problem
		}
		for _, c := range v.Cells {
			lo, hi = math.Min(lo, c), math.Max(hi, c)
		}
		switch mode {
		case "series":
			p.Voltage += v.Voltage
			p.Current += v.Current / n
			p.SOC = math.Min(p.SOC, v.SOC)
			p.Remaining = math.Min(p.Remaining, v.Remaining)
			p.remainingFullest = math.Max(p.remainingFullest, v.Remaining)
			p.Capacity = math.Min(p.Capacity, v.Capacity)
		default: // parallel
			p.Voltage += v.Voltage / n
			p.Current += v.Current
		}
	}
	if mode != "series" {
		p.Remaining, p.Capacity = 0, 0
		for _, v := range vs {
			p.Remaining += v.Remaining
			p.Capacity += v.Capacity
		}
		p.SOC = 0
		if p.Capacity > 0 {
			p.SOC = math.Round(p.Remaining / p.Capacity * 100)
		}
	}
	p.Voltage = round(p.Voltage, 2)
	p.Current = round(p.Current, 1)
	p.Power = round(p.Power, 1)
	p.Energy = round(p.Energy, 2)
	p.Remaining = round(p.Remaining, 1)
	if hi >= lo {
		p.CellDelta = math.Round((hi - lo) * 1000)
	}
	return p
}

// packCycles: Vollzyklen des Packs als Mittel der Akkus (in Reihe fließt durch alle derselbe
// Strom; parallel teilt er sich bei gleicher Kapazität gleichmäßig auf).
func packCycles(vs []Values) *float64 {
	sum := 0.0
	for _, v := range vs {
		if v.FullCycles == nil {
			return nil
		}
		sum += *v.FullCycles
	}
	if len(vs) == 0 {
		return nil
	}
	c := round(sum/float64(len(vs)), 2)
	return &c
}
