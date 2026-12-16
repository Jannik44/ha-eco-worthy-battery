package main

// Protokoll des ECO-WORTHY BMS "BW 02/0B" (nach aiobmsble, ecoworthy_bms.py).
//
// Nach zwei Start-Befehlen auf fff2 sendet das BMS fortlaufend zwei Rahmen auf fff1:
//   [6 Byte MAC] [0xA1|0xA2] … payload … [CRC16-Modbus, little endian]
// Die CRC läuft über alles außer den letzten 2 Bytes. Werte sind big endian.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

var initCmds = [][]byte{
	{0xff, 0x08, 0x02, 0x00, 0x0b, 0x01, 0x00, 0x64, 0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x00, 0x2d},
	{0xff, 0x08, 0x02, 0x00, 0x0b, 0x01, 0x00, 0x14, 0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x65, 0xef},
}

const (
	frameA1 = 0xA1
	frameA2 = 0xA2
	// Temperaturfühler ohne Sensor melden -1000 (= -100,0 °C)
	tempUnused = -100.0
)

type Values struct {
	SOC       float64 `json:"soc"`
	SOH       float64 `json:"soh"`
	Voltage   float64 `json:"voltage"`
	Current   float64 `json:"current"`
	Power     float64 `json:"power"`
	Capacity  float64 `json:"capacity"`
	Remaining float64 `json:"remaining"`
	Energy    float64 `json:"energy"` // kWh, Restkapazität × Nennspannung
	Problem   int     `json:"problem"`
	// Statusbytes aus A1 (aus Mitschnitten abgeleitet, nicht dokumentiert)
	ChargeEnabled int        `json:"charge_enabled"` // [29]: 0 = BMS sperrt das Laden
	StatusB       int        `json:"status_b"`       // [37]: Ladegerät angeschlossen (auch bei gesperrtem Laden)
	Cells         []float64  `json:"cells"`
	CellDelta     float64    `json:"cell_delta"`
	Temps         []*float64 `json:"temps"` // nil = Fühler nicht belegt
	// Register 0 des A1-Rahmens. Kein Zyklenzähler: bleibt bei beiden Akkus auch nach
	// mehreren Vollzyklen konstant 8 (wie die Modbus-Adresse des BMS im Rahmen)
	Cycles int `json:"cycles"`

	// Vom Add-on berechnet (tracker.go), nicht vom BMS geliefert
	EnergyIn   float64  `json:"energy_in"`   // kWh insgesamt geladen
	EnergyOut  float64  `json:"energy_out"`  // kWh insgesamt entladen
	FullCycles *float64 `json:"full_cycles"` // entnommene Ah ÷ volle Kapazität laut BMS
	ChargeTime *float64 `json:"charge_time"` // min bis voll, nil = lädt nicht
	Runtime    *float64 `json:"runtime"`     // min bis leer, nil = entlädt nicht

	// Pack in Reihe: Restkapazität des vollsten Akkus – dessen BMS beendet das Laden
	// für den ganzen Strang (0 = wie Remaining)
	remainingFullest float64
}

// nominalCellVoltage ist die Nennspannung einer LiFePO4-Zelle (4 Zellen = 12,8 V).
const nominalCellVoltage = 3.2

// energyOf rechnet die Restkapazität mit der Nennspannung in kWh um. Die aktuelle
// Spannung wäre falsch: voll geladen liegt sie bei ~14 V und täuscht ~10 % mehr vor.
func energyOf(remainingAh float64, cells int) float64 {
	return round(remainingAh*nominalCellVoltage*float64(cells)/1000, 2)
}

func crcModbus(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range data {
		crc ^= uint16(b)
		for i := 0; i < 8; i++ {
			if crc&1 != 0 {
				crc = crc>>1 ^ 0xA001
			} else {
				crc >>= 1
			}
		}
	}
	return crc
}

// checkFrame prüft MAC-Präfix, Typ und CRC und liefert den Rahmentyp (0 = ungültig).
func checkFrame(d, mac []byte) byte {
	if len(d) < 10 || string(d[:6]) != string(mac) || (d[6] != frameA1 && d[6] != frameA2) {
		return 0
	}
	if crcModbus(d[:len(d)-2]) != binary.LittleEndian.Uint16(d[len(d)-2:]) {
		return 0
	}
	return d[6]
}

func u16(d []byte, i int) int { return int(binary.BigEndian.Uint16(d[i:])) }
func s16(d []byte, i int) int { return int(int16(binary.BigEndian.Uint16(d[i:]))) }

func round(f float64, digits int) float64 {
	p := math.Pow(10, float64(digits))
	return math.Round(f*p) / p
}

// decode wertet einen A1- und einen A2-Rahmen (inkl. MAC-Präfix) aus.
func decode(a1, a2 []byte) (Values, error) {
	var v Values
	if len(a1) < 53 {
		return v, fmt.Errorf("A1-Rahmen zu kurz (%d Byte)", len(a1))
	}
	if len(a2) < 82 {
		return v, fmt.Errorf("A2-Rahmen zu kurz (%d Byte)", len(a2))
	}
	v.SOC = float64(u16(a1, 14))
	v.SOH = float64(u16(a1, 16))
	v.Voltage = float64(u16(a1, 18)) / 100
	v.Current = float64(s16(a1, 20)) / 10 // Rahmen mit MAC-Präfix: 0,1 A Auflösung, + = Laden
	v.Capacity = float64(u16(a1, 24)) / 100
	v.Problem = u16(a1, 49)
	v.ChargeEnabled = int(a1[29])
	v.StatusB = int(a1[37])
	v.Cycles = u16(a1, 12)
	v.Power = round(v.Voltage*v.Current, 1)
	v.Remaining = round(v.SOC*v.Capacity/100, 1)

	n := u16(a2, 12)
	if n < 1 || n > 32 || 14+2*n > 78 {
		return v, fmt.Errorf("unplausible Zellanzahl %d", n)
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for i := 0; i < n; i++ {
		c := float64(u16(a2, 14+2*i)) / 1000
		v.Cells = append(v.Cells, c)
		lo, hi = math.Min(lo, c), math.Max(hi, c)
	}
	v.CellDelta = math.Round((hi - lo) * 1000)
	v.Energy = energyOf(v.Remaining, n)

	nt := u16(a2, 78)
	if nt > 8 || len(a2) < 80+2*nt+2 {
		return v, fmt.Errorf("unplausible Anzahl Temperaturfühler %d", nt)
	}
	for i := 0; i < nt; i++ {
		t := float64(s16(a2, 80+2*i)) / 10
		if t <= tempUnused {
			v.Temps = append(v.Temps, nil)
			continue
		}
		v.Temps = append(v.Temps, &t)
	}
	if v.Voltage == 0 {
		return v, errors.New("Spannung 0 V – Rahmen unplausibel")
	}
	return v, nil
}
