package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"
)

type BatteryOption struct {
	MAC  string `json:"mac"`
	Name string `json:"name"`
}

type Options struct {
	Batteries    []BatteryOption `json:"batteries"`
	Pack         string          `json:"pack"`
	Adapter      string          `json:"adapter"`
	ScanInterval int             `json:"scan_interval"`
	MQTTHost     string          `json:"mqtt_host"`
	MQTTPort     int             `json:"mqtt_port"`
	MQTTUser     string          `json:"mqtt_user"`
	MQTTPassword string          `json:"mqtt_password"`
}

// Device beschreibt ein Gerät in Home Assistant (ein Akku oder das Pack).
type Device struct {
	ID    string // eindeutig: MAC ohne Doppelpunkte bzw. "pack"
	Slug  string // Teil der Entitäts-ID: sensor.ecoworthy_<slug>_soc
	Name  string
	MAC   string
	Model string
}

func loadOptions(path string) Options {
	o := Options{Adapter: "hci0", ScanInterval: 30, MQTTPort: 1883, Pack: "none"}
	data, err := os.ReadFile(path)
	if err != nil {
		log.Printf("Keine Optionen unter %s (%v), nutze Standardwerte", path, err)
		return o
	}
	if len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &o); err != nil {
			log.Fatalf("Optionen ungültig: %v", err)
		}
	}
	if o.Adapter == "" {
		o.Adapter = "hci0"
	}
	if o.ScanInterval < 10 {
		o.ScanInterval = 10
	}
	if o.MQTTPort == 0 {
		o.MQTTPort = 1883
	}
	if o.Pack != "series" && o.Pack != "parallel" {
		o.Pack = "none"
	}
	return o
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(s string) string {
	s = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss").Replace(strings.ToLower(s))
	return strings.Trim(nonSlug.ReplaceAllString(s, "_"), "_")
}

// newDevice: Name aus den Optionen, sonst aus dem BLE-Namen („ECO-WORTHY 0B_DF6A“ → df6a).
func newDevice(mac, name, bleName string) Device {
	mac = strings.ToUpper(strings.TrimSpace(mac))
	id := strings.ToLower(strings.ReplaceAll(mac, ":", ""))
	slug := slugify(name)
	if slug == "" {
		if i := strings.LastIndex(bleName, "_"); i >= 0 && i < len(bleName)-1 {
			slug = slugify(bleName[i+1:])
		} else {
			slug = id[len(id)-4:]
		}
	}
	if name == "" {
		name = "Akku " + strings.ToUpper(slug)
	}
	return Device{ID: id, Slug: slug, Name: "ECO-WORTHY " + name, MAC: mac, Model: "LiFePO4 (BMS BW02)"}
}

// Publisher stellt die Werte in Home Assistant bereit.
type Publisher interface {
	Publish(d Device, v Values) error
	SetAvailable(d Device, ok bool)
	Name() string
}

func state(v Values) string {
	switch {
	case v.Current > 0:
		return "lädt"
	case v.Current < 0:
		return "entlädt"
	}
	return "Ruhe"
}

func printValues(v Values) {
	fmt.Printf("Ladestand (SOC):  %.0f %%  (~%.0f von %.0f Ah, %.2f kWh)\n", v.SOC, v.Remaining, v.Capacity, v.Energy)
	fmt.Printf("Spannung:         %.2f V\n", v.Voltage)
	fmt.Printf("Strom:            %+.1f A  (%s, %+.0f W)\n", v.Current, state(v), v.Power)
	fmt.Printf("Gesundheit (SOH): %.0f %%\n", v.SOH)
	if len(v.Cells) > 0 {
		cells := make([]string, len(v.Cells))
		for i, c := range v.Cells {
			cells[i] = fmt.Sprintf("%.3f V", c)
		}
		fmt.Printf("Zellen:           %s   (Δ %.0f mV)\n", strings.Join(cells, "  "), v.CellDelta)
	} else {
		fmt.Printf("Zellendrift:      %.0f mV\n", v.CellDelta)
	}
	if len(v.Temps) > 0 {
		var temps []string
		for _, t := range v.Temps {
			if t == nil {
				temps = append(temps, "–")
			} else {
				temps = append(temps, fmt.Sprintf("%.1f °C", *t))
			}
		}
		fmt.Printf("Temperaturen:     %s\n", strings.Join(temps, "  "))
	}
	fmt.Printf("Fehlercode:       %d\n", v.Problem)
}

type battery struct {
	dev     Device
	lastOK  time.Time
	offline bool
}

func main() {
	optsPath := flag.String("options", "/data/options.json", "Pfad zur Optionsdatei")
	once := flag.Bool("once", false, "Einmal lesen, ausgeben und beenden (Test)")
	asJSON := flag.Bool("json", false, "Mit -once: Ausgabe als JSON")
	macs := flag.String("mac", "", "MAC-Adresse(n) der Akkus, kommagetrennt (überschreibt die Option)")
	adapter := flag.String("adapter", "", "Bluetooth-Adapter, z. B. hci0 (überschreibt die Option)")
	pack := flag.String("pack", "", "none, series oder parallel (überschreibt die Option)")
	debug := flag.Bool("debug", false, "Empfangene Rohrahmen ins Log schreiben")
	flag.Parse()
	log.SetFlags(log.LstdFlags)

	o := loadOptions(*optsPath)
	if *macs != "" {
		o.Batteries = nil
		for _, m := range strings.Split(*macs, ",") {
			o.Batteries = append(o.Batteries, BatteryOption{MAC: m})
		}
	}
	if *adapter != "" {
		o.Adapter = *adapter
	}
	if *pack != "" {
		o.Pack = *pack
	}
	if o.Pack != "series" && o.Pack != "parallel" {
		o.Pack = "none"
	}
	r := &bleReader{adapter: o.Adapter, debug: *debug}

	// Beim Stoppen (SIGTERM vom Supervisor) Bluetooth-Verbindungen sauber trennen
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		s := <-sigs
		log.Printf("%v empfangen – beende", s)
		DisconnectAll()
		os.Exit(0)
	}()

	// Akkus festlegen: aus den Optionen oder automatisch alle „ECO-WORTHY …“ in Reichweite
	var bats []*battery
	for len(bats) == 0 {
		if len(o.Batteries) > 0 {
			for _, b := range o.Batteries {
				bats = append(bats, &battery{dev: newDevice(b.MAC, b.Name, "")})
			}
			break
		}
		log.Printf("Suche ECO-WORTHY-Akkus über %s …", o.Adapter)
		found, err := r.Discover(15 * time.Second)
		if err != nil {
			log.Printf("Suche fehlgeschlagen: %v", err)
		}
		for _, f := range found {
			log.Printf("Gefunden: %s (%s)", f.Name, f.MAC)
			bats = append(bats, &battery{dev: newDevice(f.MAC, "", f.Name)})
		}
		if len(bats) == 0 {
			if *once {
				log.Fatal("Kein Akku gefunden")
			}
			log.Printf("Kein Akku gefunden – neuer Versuch in 60s")
			time.Sleep(60 * time.Second)
		}
	}
	usePack := o.Pack != "none" && len(bats) > 1
	for _, b := range bats {
		log.Printf("Akku: %s (%s) → sensor.ecoworthy_%s_*", b.dev.Name, b.dev.MAC, b.dev.Slug)
	}
	if usePack {
		log.Printf("Akkupack: %d Akkus, %s → sensor.ecoworthy_pack_*", len(bats), map[string]string{"series": "Reihe", "parallel": "parallel"}[o.Pack])
	}
	packDev := Device{ID: "pack", Slug: "pack", Name: "ECO-WORTHY Akkupack", Model: fmt.Sprintf("%d Akkus (%s)", len(bats), o.Pack)}

	readAll := func() ([]Values, bool) {
		vals := make([]Values, len(bats))
		all := true
		for i, b := range bats {
			v, err := r.Read(b.dev.MAC)
			if err != nil { // ein zweiter Versuch, das BMS antwortet gelegentlich nicht
				time.Sleep(2 * time.Second)
				v, err = r.Read(b.dev.MAC)
			}
			if err != nil {
				log.Printf("%s: %v", b.dev.Name, err)
				all = false
				continue
			}
			vals[i] = v
		}
		return vals, all
	}

	if *once {
		vals, all := readAll()
		for i, b := range bats {
			if vals[i].Voltage == 0 {
				continue
			}
			fmt.Printf("\n== %s (%s)\n", b.dev.Name, b.dev.MAC)
			if *asJSON {
				out, _ := json.MarshalIndent(vals[i], "", "  ")
				fmt.Println(string(out))
			} else {
				printValues(vals[i])
			}
		}
		if usePack && all {
			fmt.Printf("\n== %s\n", packDev.Name)
			printValues(combine(o.Pack, vals))
		}
		if !all {
			os.Exit(1)
		}
		return
	}

	var pub Publisher
	for {
		var err error
		if pub, err = newPublisher(o); err == nil {
			break
		}
		log.Printf("Kein Weg zu Home Assistant: %v – neuer Versuch in 30s", err)
		time.Sleep(30 * time.Second)
	}
	log.Printf("Veröffentliche über %s", pub.Name())

	// Nach so langer Zeit ohne Daten werden die Sensoren als „nicht verfügbar“ markiert
	staleAfter := time.Duration(max(5*o.ScanInterval, 300)) * time.Second
	packOffline := false
	start := time.Now()
	for _, b := range bats {
		b.lastOK = start
	}

	tick := time.NewTicker(time.Duration(o.ScanInterval) * time.Second)
	defer tick.Stop()
	for {
		vals, all := readAll()
		for i, b := range bats {
			v := vals[i]
			if v.Voltage == 0 { // Lesefehler, bereits geloggt
				if !b.offline && time.Since(b.lastOK) > staleAfter {
					b.offline = true
					pub.SetAvailable(b.dev, false)
				}
				continue
			}
			b.lastOK = time.Now()
			if b.offline {
				b.offline = false
				pub.SetAvailable(b.dev, true)
			}
			log.Printf("%s: SOC %.0f %% | %.2f V | %+.1f A (%+.0f W) | Δ %.0f mV | Fehler %d",
				b.dev.Name, v.SOC, v.Voltage, v.Current, v.Power, v.CellDelta, v.Problem)
			if err := pub.Publish(b.dev, v); err != nil {
				log.Printf("Fehler beim Veröffentlichen: %v", err)
			}
		}
		if usePack {
			anyOffline := false
			for _, b := range bats {
				anyOffline = anyOffline || b.offline
			}
			if anyOffline != packOffline {
				packOffline = anyOffline
				pub.SetAvailable(packDev, !packOffline)
			}
		}
		if usePack && all {
			p := combine(o.Pack, vals)
			log.Printf("Akkupack: SOC %.0f %% | %.2f V | %+.0f W | %.2f kWh", p.SOC, p.Voltage, p.Power, p.Energy)
			if err := pub.Publish(packDev, p); err != nil {
				log.Printf("Fehler beim Veröffentlichen: %v", err)
			}
		}
		<-tick.C
	}
}

// newPublisher: MQTT (eigene Optionen oder Supervisor-MQTT-Dienst),
// sonst Fallback auf die Home Assistant REST-API.
func newPublisher(o Options) (Publisher, error) {
	cfg, err := mqttConfig(o)
	if err == nil {
		return newMQTTPublisher(cfg)
	}
	log.Printf("Kein MQTT verfügbar (%v) – nutze Home Assistant REST-API", err)
	return newRESTPublisher()
}
