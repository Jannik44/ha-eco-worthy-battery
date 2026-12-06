package main

import (
	"encoding/hex"
	"testing"
)

// Echte Rahmen eines ECO-WORTHY 12 V 314 Ah (MAC C0:D1:1F:F5:9B:3B), aufgenommen am 03.12.2026
const (
	testA1 = "c0d11ff59b3ba100000803440008001d00640531003200007aa8000100010000000000000001000000010000ffff00000000000000000000000300007aa800000000000000000000000000000000000038ac"
	testA2 = "c0d11ff59b3ba2000008035600040cfa0cfb0cfc0cfbffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff00030081006d0067fc18fc18fc18fc18fc18fc18b7d1"
)

func mustHex(t *testing.T, s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDecode(t *testing.T) {
	mac := mustHex(t, "c0d11ff59b3b")
	a1, a2 := mustHex(t, testA1), mustHex(t, testA2)
	if checkFrame(a1, mac) != frameA1 || checkFrame(a2, mac) != frameA2 {
		t.Fatal("CRC/Präfix-Prüfung schlägt fehl")
	}
	if checkFrame(a1, mustHex(t, "c1060d2e3d7e")) != 0 {
		t.Fatal("Rahmen eines anderen Akkus akzeptiert")
	}
	bad := append([]byte{}, a1...)
	bad[20] ^= 1
	if checkFrame(bad, mac) != 0 {
		t.Fatal("Rahmen mit falscher CRC akzeptiert")
	}

	v, err := decode(a1, a2)
	if err != nil {
		t.Fatal(err)
	}
	if v.Cycles != 8 {
		t.Fatalf("Zyklen = %d", v.Cycles)
	}
	want := Values{SOC: 29, SOH: 100, Voltage: 13.29, Current: 5.0, Capacity: 314, Problem: 0, CellDelta: 2}
	if v.SOC != want.SOC || v.SOH != want.SOH || v.Voltage != want.Voltage || v.Current != want.Current ||
		v.Capacity != want.Capacity || v.Problem != want.Problem || v.CellDelta != want.CellDelta {
		t.Fatalf("decode = %+v", v)
	}
	if len(v.Cells) != 4 || v.Cells[0] != 3.322 || v.Cells[3] != 3.323 {
		t.Fatalf("Zellen = %v", v.Cells)
	}
	if len(v.Temps) != 3 || *v.Temps[0] != 12.9 || *v.Temps[2] != 10.3 {
		t.Fatalf("Temperaturen = %v", v.Temps)
	}
	if v.Power != 66.4 || v.Remaining != 91.1 {
		t.Fatalf("Leistung/Rest = %v / %v", v.Power, v.Remaining)
	}
}

func TestCombineSeries(t *testing.T) {
	a := Values{SOC: 30, SOH: 100, Voltage: 13.3, Current: 5, Power: 66.5, Capacity: 314, Remaining: 94.2, Energy: 1.25, Cells: []float64{3.32, 3.33}}
	b := Values{SOC: 28, SOH: 99, Voltage: 13.2, Current: 5, Power: 66, Capacity: 314, Remaining: 87.9, Energy: 1.16, Cells: []float64{3.30, 3.31}}
	p := combine("series", []Values{a, b})
	if p.Voltage != 26.5 || p.Current != 5 || p.SOC != 28 || p.Remaining != 87.9 || p.Capacity != 314 ||
		p.Power != 132.5 || p.Energy != 2.41 || p.SOH != 99 || p.CellDelta != 30 {
		t.Fatalf("series = %+v", p)
	}
	if c, _ := packAwareTimes(p, 5); c == nil || *c != 2638 { // vollster Akku: (314-94,2)/5 A
		t.Fatalf("Pack-Restladezeit = %v", c)
	}
	if _, r := packAwareTimes(p, -5); r == nil || *r != 1055 { // leerster Akku: 87,9/5 A
		t.Fatalf("Pack-Restlaufzeit = %v", r)
	}
	q := combine("parallel", []Values{a, b})
	if q.Voltage != 13.25 || q.Current != 10 || q.Capacity != 628 || q.Remaining != 182.1 || q.SOC != 29 {
		t.Fatalf("parallel = %+v", q)
	}
}

func TestDevice(t *testing.T) {
	d := newDevice("c1:06:0d:2e:3d:7e", "", "ECO-WORTHY 0B_DF6A")
	if d.ID != "c1060d2e3d7e" || d.Slug != "df6a" || d.Name != "ECO-WORTHY Akku DF6A" || d.MAC != "C1:06:0D:2E:3D:7E" {
		t.Fatalf("%+v", d)
	}
	if d := newDevice("C0:D1:1F:F5:9B:3B", "Vorne Links", ""); d.Slug != "vorne_links" || d.Name != "ECO-WORTHY Vorne Links" {
		t.Fatalf("%+v", d)
	}
}

// DF6A am 04.12.2026 bei 100 %: Zelle 1 hat 3,65 V erreicht, das BMS sperrt das Laden (Fehlercode 256).
func TestDecodeChargeProtection(t *testing.T) {
	a1 := mustHex(t, "c1060d2e3d7ea10000080344000800640064056c000000007aa8000100000000000000000001000000000000ffff00000001000000000000000300007aa80000000000000000000000000000000000004a00")
	a2 := mustHex(t, "c1060d2e3d7ea2000008035600040dbb0d8e0d6a0d85ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff000300dc00da00d7fc18fc18fc18fc18fc18fc181146")
	if checkFrame(a1, mustHex(t, "c1060d2e3d7e")) != frameA1 {
		t.Fatal("CRC")
	}
	v, err := decode(a1, a2)
	if err != nil {
		t.Fatal(err)
	}
	if v.Problem != 256 || v.ChargeEnabled != 0 || v.StatusB != 1 || v.SOC != 100 {
		t.Fatalf("decode = %+v", v)
	}
	// Normalfall beim Laden: freigegeben
	n, _ := decode(mustHex(t, testA1), mustHex(t, testA2))
	if n.ChargeEnabled != 1 || n.Problem != 0 {
		t.Fatalf("Laden: %+v", n)
	}
}

// Voll geladen (~14 V) darf der Energieinhalt nicht über der Nennenergie liegen: 314 Ah × 12,8 V.
func TestEnergyNominal(t *testing.T) {
	if e := energyOf(314, 4); e != 4.02 {
		t.Fatalf("Energieinhalt = %v kWh, erwartet 4,02", e)
	}
}
