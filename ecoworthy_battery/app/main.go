package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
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
	Mode         string          `json:"mode"`
	ScanInterval int             `json:"scan_interval"`
	LiveInterval int             `json:"live_interval"`
	MQTTHost     string          `json:"mqtt_host"`
	MQTTPort     int             `json:"mqtt_port"`
	MQTTUser     string          `json:"mqtt_user"`
	MQTTPassword string          `json:"mqtt_password"`
	Debug        bool            `json:"debug"`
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
	o := Options{Adapter: "hci0", Mode: "poll", ScanInterval: 30, LiveInterval: 4, MQTTPort: 1883, Pack: "none"}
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
	if o.LiveInterval < 1 {
		o.LiveInterval = 4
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
	if v.Cycles > 0 {
		fmt.Printf("Register 0:       %d (kein Zyklenzähler)\n", v.Cycles)
	}
	if v.ChargeTime != nil {
		fmt.Printf("Restladezeit:     %s  (voll um %s)\n", fmtMinutes(*v.ChargeTime),
			time.Now().Add(time.Duration(*v.ChargeTime)*time.Minute).Format("15:04"))
	}
	if v.Runtime != nil {
		fmt.Printf("Restlaufzeit:     %s  (leer um %s)\n", fmtMinutes(*v.Runtime),
			time.Now().Add(time.Duration(*v.Runtime)*time.Minute).Format("15:04"))
	}
}

func fmtMinutes(m float64) string {
	return fmt.Sprintf("%d h %02d min", int(m)/60, int(m)%60)
}

type battery struct {
	dev Device
	tr  *tracker

	mu       sync.Mutex
	latest   Values
	latestAt time.Time
	lastOK   time.Time // letzter erfolgreicher Datensatz (für „nicht verfügbar“)
	offline  bool
	lastLog  time.Time
}

// sample übernimmt einen neuen Messwert (Energiezähler laufen mit jedem Wert mit).
func (b *battery) sample(v Values, now time.Time) {
	b.tr.add(v, now)
	b.mu.Lock()
	b.latest, b.latestAt = v, now
	b.mu.Unlock()
}

func (b *battery) get() (Values, time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.latest, b.latestAt
}

func main() {
	optsPath := flag.String("options", "/data/options.json", "Pfad zur Optionsdatei")
	statePath := flag.String("state", "/data/counters.json", "Datei für die Energiezähler")
	once := flag.Bool("once", false, "Einmal lesen, ausgeben und beenden (Test)")
	asJSON := flag.Bool("json", false, "Mit -once: Ausgabe als JSON")
	macs := flag.String("mac", "", "MAC-Adresse(n) der Akkus, kommagetrennt (überschreibt die Option)")
	adapter := flag.String("adapter", "", "Bluetooth-Adapter, z. B. hci0 (überschreibt die Option)")
	pack := flag.String("pack", "", "none, series oder parallel (überschreibt die Option)")
	mode := flag.String("mode", "", "poll oder live (überschreibt die Option)")
	interval := flag.Int("interval", 0, "Abfrage- bzw. Sendeintervall in s (überschreibt die Option)")
	debug := flag.Bool("debug", false, "Empfangene Rohrahmen ins Log schreiben")
	simulate := flag.Bool("simulate", false, "Entwicklung: kein Bluetooth, zwei simulierte Akkus")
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
	if *mode != "" {
		o.Mode = *mode
	}
	if o.Mode != "live" {
		o.Mode = "poll"
	}
	if *interval > 0 {
		o.ScanInterval, o.LiveInterval = *interval, *interval
	}
	r := &bleReader{adapter: o.Adapter, debug: *debug || o.Debug}

	// Beim Stoppen (SIGTERM vom Supervisor) Zählerstände sichern und
	// Bluetooth-Verbindungen sauber trennen
	var store atomic.Pointer[counterStore]
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		s := <-sigs
		log.Printf("%v empfangen – beende", s)
		if cs := store.Load(); cs != nil {
			cs.save()
		}
		DisconnectAll()
		os.Exit(0)
	}()

	// Akkus festlegen: aus den Optionen oder automatisch alle „ECO-WORTHY …“ in Reichweite
	var devs []Device
	if *simulate && len(o.Batteries) == 0 {
		devs = []Device{newDevice("00:00:00:00:00:01", "Sim 1", ""), newDevice("00:00:00:00:00:02", "Sim 2", "")}
	}
	for len(devs) == 0 {
		if len(o.Batteries) > 0 {
			for _, b := range o.Batteries {
				devs = append(devs, newDevice(b.MAC, b.Name, ""))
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
			devs = append(devs, newDevice(f.MAC, "", f.Name))
		}
		if len(devs) == 0 {
			if *once {
				log.Fatal("Kein Akku gefunden")
			}
			log.Printf("Kein Akku gefunden – neuer Versuch in 60s")
			time.Sleep(60 * time.Second)
		}
	}
	usePack := o.Pack != "none" && len(devs) > 1
	for _, d := range devs {
		log.Printf("Akku: %s (%s) → sensor.ecoworthy_%s_*", d.Name, d.MAC, d.Slug)
	}
	if usePack {
		log.Printf("Akkupack: %d Akkus, %s → sensor.ecoworthy_pack_*", len(devs), map[string]string{"series": "Reihe", "parallel": "parallel"}[o.Pack])
	}
	packDev := Device{ID: "pack", Slug: "pack", Name: "ECO-WORTHY Akkupack", Model: fmt.Sprintf("%d Akkus (%s)", len(devs), o.Pack)}

	read := func(d Device) (Values, error) {
		if *simulate {
			return simulatedValues(d), nil
		}
		v, err := r.Read(d.MAC)
		if err != nil { // ein zweiter Versuch, das BMS antwortet gelegentlich nicht
			time.Sleep(2 * time.Second)
			v, err = r.Read(d.MAC)
		}
		return v, err
	}

	if *once {
		vals := make([]Values, len(devs))
		all := true
		for i, d := range devs {
			v, err := read(d)
			if err != nil {
				log.Printf("%s: %v", d.Name, err)
				all = false
				continue
			}
			v.ChargeTime, v.Runtime = remainingTimes(v.Capacity, v.Remaining, v.Current)
			vals[i] = v
			fmt.Printf("\n== %s (%s)\n", d.Name, d.MAC)
			if *asJSON {
				out, _ := json.MarshalIndent(v, "", "  ")
				fmt.Println(string(out))
			} else {
				printValues(v)
			}
		}
		if usePack && all {
			p := combine(o.Pack, vals)
			p.ChargeTime, p.Runtime = packAwareTimes(p, p.Current)
			fmt.Printf("\n== %s\n", packDev.Name)
			printValues(p)
		}
		if !all {
			os.Exit(1)
		}
		return
	}

	// Lücken bis maxGap werden bei den Energiezählern überbrückt
	maxGap := 30 * time.Second
	if o.Mode == "poll" {
		maxGap = time.Duration(max(2*o.ScanInterval+30, 120)) * time.Second
	}
	bats := make([]*battery, len(devs))
	cs := &counterStore{path: *statePath, trackers: map[string]*tracker{}}
	for i, d := range devs {
		bats[i] = &battery{dev: d, tr: newTracker(maxGap)}
		cs.trackers[d.ID] = bats[i].tr
	}
	packTr := newTracker(maxGap) // nur für den geglätteten Pack-Strom
	cs.load()
	store.Store(cs)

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
	logEvery := time.Duration(0) // Poll: jede Abfrage loggen
	if o.Mode == "live" {
		staleAfter = time.Duration(max(5*o.LiveInterval, 60)) * time.Second
		logEvery = time.Minute
	}
	start := time.Now()
	for _, b := range bats {
		b.lastOK = start
	}
	packOffline := false
	lastSave := time.Now()

	// publishAll sendet alle Akkus, deren letzter Wert neuer als since ist, und das Pack.
	publishAll := func(since time.Time) {
		now := time.Now()
		vals := make([]Values, len(bats))
		all := true
		for i, b := range bats {
			v, at := b.get()
			if at.IsZero() || !at.After(since) {
				all = false
				if !b.offline && now.Sub(b.lastOK) > staleAfter {
					b.offline = true
					pub.SetAvailable(b.dev, false)
				}
				continue
			}
			b.lastOK = at
			if b.offline {
				b.offline = false
				pub.SetAvailable(b.dev, true)
			}
			b.tr.apply(&v)
			vals[i] = v
			if now.Sub(b.lastLog) >= logEvery {
				b.lastLog = now
				log.Printf("%s: SOC %.0f %% | %.2f V | %+.1f A (%+.0f W) | Δ %.0f mV | %.3f/%.3f kWh geladen/entladen",
					b.dev.Name, v.SOC, v.Voltage, v.Current, v.Power, v.CellDelta, v.EnergyIn, v.EnergyOut)
			}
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
			if all {
				p := combine(o.Pack, vals)
				packTr.add(p, now)
				packTr.apply(&p)
				p.EnergyIn, p.EnergyOut = 0, 0
				for _, v := range vals {
					p.EnergyIn += v.EnergyIn
					p.EnergyOut += v.EnergyOut
				}
				p.EnergyIn, p.EnergyOut = round(p.EnergyIn, 4), round(p.EnergyOut, 4)
				p.FullCycles = packCycles(vals)
				if logEvery == 0 || bats[0].lastLog.Equal(now) {
					log.Printf("Akkupack: SOC %.0f %% | %.2f V | %+.0f W | %.2f kWh", p.SOC, p.Voltage, p.Power, p.Energy)
				}
				if err := pub.Publish(packDev, p); err != nil {
					log.Printf("Fehler beim Veröffentlichen: %v", err)
				}
			}
		}
		if time.Since(lastSave) >= time.Minute {
			cs.save()
			lastSave = time.Now()
		}
	}

	if o.Mode == "live" {
		log.Printf("Live-Modus: Verbindungen bleiben bestehen, Senden alle %ds", o.LiveInterval)
		for i, b := range bats {
			go func(b *battery, delay time.Duration) {
				time.Sleep(delay) // gleichzeitiger Verbindungsaufbau scheitert oft
				for *simulate {
					b.sample(simulatedValues(b.dev), time.Now())
					time.Sleep(500 * time.Millisecond)
				}
				for !shuttingDown.Load() {
					err := r.Stream(context.Background(), b.dev.MAC, func(v Values) { b.sample(v, time.Now()) })
					log.Printf("%s: %v – neuer Verbindungsversuch in 5s", b.dev.Name, err)
					time.Sleep(5 * time.Second)
				}
			}(b, time.Duration(i)*3*time.Second)
		}
		every := time.Duration(o.LiveInterval) * time.Second
		tick := time.NewTicker(every)
		defer tick.Stop()
		for range tick.C {
			// Werte gelten als aktuell, solange der Datenstrom läuft
			publishAll(time.Now().Add(-max(3*every, silenceTimeout)))
		}
	}

	tick := time.NewTicker(time.Duration(o.ScanInterval) * time.Second)
	defer tick.Stop()
	for {
		cycle := time.Now()
		for i, b := range bats {
			v, err := read(b.dev)
			if err != nil {
				log.Printf("%s: %v", b.dev.Name, err)
				continue
			}
			bats[i].sample(v, time.Now())
		}
		publishAll(cycle)
		<-tick.C
	}
}

// Wie oft beim Start nach MQTT gefragt wird, bevor auf die REST-API ausgewichen wird
// (der Supervisor meldet den MQTT-Dienst z. B. direkt nach einem Neustart noch nicht).
const (
	mqttStartAttempts = 8
	mqttStartDelay    = 15 * time.Second
	mqttRecheck       = 5 * time.Minute
)

// newPublisher: MQTT (eigene Optionen oder Supervisor-MQTT-Dienst). Ist MQTT auch
// nach mehreren Versuchen nicht verfügbar, wird vorerst die Home Assistant REST-API
// genutzt und regelmäßig geprüft, ob MQTT verfügbar geworden ist.
func newPublisher(o Options) (Publisher, error) {
	var err error
	for attempt := 1; attempt <= mqttStartAttempts; attempt++ {
		var cfg mqttCfg
		if cfg, err = mqttConfig(o); err == nil {
			return newMQTTPublisher(cfg)
		}
		if os.Getenv("SUPERVISOR_TOKEN") == "" {
			break // ohne Supervisor (lokaler Test) gibt es keinen Grund zu warten
		}
		if attempt < mqttStartAttempts {
			log.Printf("Kein MQTT verfügbar (%v) – Versuch %d/%d, nächster in %s",
				err, attempt, mqttStartAttempts, mqttStartDelay)
			time.Sleep(mqttStartDelay)
		}
	}
	rest, rerr := newRESTPublisher()
	if rerr != nil {
		return nil, fmt.Errorf("weder MQTT (%v) noch REST-API (%v)", err, rerr)
	}
	log.Printf("Kein MQTT verfügbar (%v) – nutze vorerst die Home Assistant REST-API, prüfe alle %s erneut. "+
		"Tipp: Mosquitto-App neu starten, damit sie sich wieder beim Supervisor anmeldet", err, mqttRecheck)
	return &fallbackPublisher{o: o, rest: rest, nextCheck: time.Now().Add(mqttRecheck)}, nil
}

// fallbackPublisher veröffentlicht über REST und wechselt zu MQTT, sobald es verfügbar ist.
type fallbackPublisher struct {
	o         Options
	rest      *restPublisher
	mqtt      Publisher
	nextCheck time.Time
}

func (f *fallbackPublisher) current() Publisher {
	if f.mqtt != nil {
		return f.mqtt
	}
	if time.Now().After(f.nextCheck) {
		f.nextCheck = time.Now().Add(mqttRecheck)
		if cfg, err := mqttConfig(f.o); err == nil {
			if p, err := newMQTTPublisher(cfg); err == nil {
				log.Printf("MQTT ist jetzt verfügbar – wechsle von der REST-API zu %s", p.Name())
				// Per REST angelegte Zustände entfernen, sonst bekommen die MQTT-Entitäten
				// in Home Assistant ein „_2“ an die Entitäts-ID angehängt
				f.rest.removeStates()
				f.mqtt = p
				return p
			} else {
				log.Printf("MQTT-Verbindung fehlgeschlagen: %v – bleibe bei der REST-API", err)
			}
		}
	}
	return f.rest
}

func (f *fallbackPublisher) Name() string                     { return f.current().Name() }
func (f *fallbackPublisher) Publish(d Device, v Values) error { return f.current().Publish(d, v) }
func (f *fallbackPublisher) SetAvailable(d Device, ok bool)   { f.current().SetAvailable(d, ok) }

// simulatedValues liefert plausible Testwerte (Entwicklung ohne Akku, siehe -simulate).
func simulatedValues(d Device) Values {
	t := float64(time.Now().UnixMilli()%60000) / 60000
	v := Values{SOC: 50, SOH: 100, Voltage: 13.30, Current: round(5+10*math.Sin(2*math.Pi*t), 1),
		Capacity: 314, Problem: 0, Cycles: 8, ChargeEnabled: 1, Cells: []float64{3.324, 3.325, 3.326, 3.325}}
	if strings.HasSuffix(d.MAC, "2") {
		v.SOC, v.Voltage = 60, 13.40
	}
	t1, t2 := 20.5, 19.8
	v.Temps = []*float64{&t1, &t2, nil}
	v.Power = round(v.Voltage*v.Current, 1)
	v.Remaining = round(v.SOC*v.Capacity/100, 1)
	v.Energy = energyOf(v.Remaining, len(v.Cells))
	v.CellDelta = 2
	return v
}
