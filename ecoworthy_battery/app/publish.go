package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type sensorDef struct {
	Key, Name, Unit, DeviceClass, StateClass, Icon, Category string
	Precision                                                int
}

// In Home Assistant standardmäßig deaktivierte Sensoren (Bedeutung unbestätigt)
var disabledByDefault = map[string]bool{"cycles": true}

// sensorList erzeugt die Sensoren passend zur Zell- und Fühleranzahl des Akkus.
func sensorList(d Device, v Values) []sensorDef {
	s := []sensorDef{
		{"soc", "Ladestand", "%", "battery", "measurement", "", "", 0},
		{"voltage", "Spannung", "V", "voltage", "measurement", "", "", 2},
		{"current", "Strom", "A", "current", "measurement", "", "", 1},
		{"power", "Leistung", "W", "power", "measurement", "", "", 0},
		{"remaining", "Restkapazität", "Ah", "", "measurement", "mdi:battery-clock", "", 0},
		{"energy", "Energieinhalt", "kWh", "energy_storage", "measurement", "", "", 2},
		{"soh", "Gesundheit (SOH)", "%", "", "measurement", "mdi:heart-pulse", "diagnostic", 0},
		{"capacity", "Volle Kapazität (BMS)", "Ah", "", "", "mdi:battery-high", "diagnostic", 0},
		{"cell_delta", "Zellendrift", "mV", "voltage", "measurement", "mdi:scale-unbalanced", "", 0},
		{"problem", "Fehlercode", "", "", "", "mdi:alert-circle-outline", "diagnostic", 0},
		// vom Add-on berechnet
		{"energy_in", "Energie geladen", "kWh", "energy", "total_increasing", "mdi:battery-arrow-up", "", 2},
		{"energy_out", "Energie entladen", "kWh", "energy", "total_increasing", "mdi:battery-arrow-down", "", 2},
		{"full_cycles", "Vollzyklen", "", "", "total_increasing", "mdi:battery-sync", "", 2},
		{"charge_time", "Restladezeit", "min", "duration", "measurement", "mdi:timer-sand", "", 0},
		{"runtime", "Restlaufzeit", "min", "duration", "measurement", "mdi:timer-sand-complete", "", 0},
		{"full_at", "Voll um", "", "timestamp", "", "mdi:battery-clock", "", 0},
		{"empty_at", "Leer um", "", "timestamp", "", "mdi:battery-clock-outline", "", 0},
	}
	if d.ID != "pack" {
		s = append(s, sensorDef{"cycles", "BMS-Register 0 (kein Zyklenzähler)", "", "", "", "mdi:counter", "diagnostic", 0},
			sensorDef{"charge_enabled", "Laden freigegeben", "", "", "", "mdi:battery-charging-wireless", "diagnostic", 0},
			sensorDef{"status_b", "Ladegerät angeschlossen", "", "", "", "mdi:power-plug-battery", "diagnostic", 0})
	}
	for i := range v.Cells {
		s = append(s, sensorDef{fmt.Sprintf("cell_%d", i+1), fmt.Sprintf("Zelle %d", i+1),
			"V", "voltage", "measurement", "", "", 3})
	}
	for i, t := range v.Temps {
		if t != nil {
			s = append(s, sensorDef{fmt.Sprintf("temp_%d", i+1), fmt.Sprintf("Temperatur %d", i+1),
				"°C", "temperature", "measurement", "", "", 1})
		}
	}
	return s
}

// atMinute liefert den Zeitpunkt now+minutes, auf volle Minuten gerundet, im ISO-Format
// (Sensoren „Voll um“ / „Leer um“; die Rundung verhindert ein Springen um Sekunden).
func atMinute(now time.Time, minutes float64) string {
	return now.Add(time.Duration(minutes * float64(time.Minute))).Round(time.Minute).Format(time.RFC3339)
}

func onOff(b int) string {
	if b != 0 {
		return "an"
	}
	return "aus"
}

// flatState liefert alle Werte als flaches JSON-Objekt (ein Schlüssel pro Sensor).
func flatState(v Values) map[string]any {
	return flatStateAt(v, time.Now())
}

func flatStateAt(v Values, now time.Time) map[string]any {
	m := map[string]any{
		"soc": v.SOC, "voltage": v.Voltage, "current": v.Current, "power": v.Power,
		"remaining": v.Remaining, "energy": v.Energy, "soh": v.SOH, "capacity": v.Capacity,
		"cell_delta": v.CellDelta, "problem": v.Problem, "state": state(v),
		"cycles": v.Cycles, "charge_enabled": onOff(v.ChargeEnabled), "status_b": onOff(v.StatusB),
		"energy_in": v.EnergyIn, "energy_out": v.EnergyOut, "full_cycles": nil,
		// null → in HA „unbekannt“
		"charge_time": nil, "runtime": nil, "full_at": nil, "empty_at": nil,
	}
	if v.FullCycles != nil {
		m["full_cycles"] = *v.FullCycles
	}
	if v.ChargeTime != nil {
		m["charge_time"] = *v.ChargeTime
		m["full_at"] = atMinute(now, *v.ChargeTime)
	}
	if v.Runtime != nil {
		m["runtime"] = *v.Runtime
		m["empty_at"] = atMinute(now, *v.Runtime)
	}
	for i, c := range v.Cells {
		m[fmt.Sprintf("cell_%d", i+1)] = c
	}
	for i, t := range v.Temps {
		if t != nil {
			m[fmt.Sprintf("temp_%d", i+1)] = *t
		}
	}
	return m
}

func sensorKeys(s []sensorDef) string {
	keys := make([]string, len(s))
	for i, d := range s {
		keys[i] = d.Key
	}
	return strings.Join(keys, ",")
}

const (
	baseTopic     = "ecoworthy_battery"
	statusTopic   = baseTopic + "/status" // Add-on online/offline (Last Will)
	haStatusTopic = "homeassistant/status"
)

func entityID(d Device, key string) string { return "sensor.ecoworthy_" + d.Slug + "_" + key }
func stateTopic(d Device) string           { return baseTopic + "/" + d.ID + "/state" }
func availTopic(d Device) string           { return baseTopic + "/" + d.ID + "/availability" }

var httpClient = &http.Client{Timeout: 10 * time.Second}

// supervisorURL lässt sich für Tests überschreiben (ECOWORTHY_SUPERVISOR_URL)
var supervisorURL = func() string {
	if u := os.Getenv("ECOWORTHY_SUPERVISOR_URL"); u != "" {
		return u
	}
	return "http://supervisor"
}()

func supervisorGet(path string, out any) error {
	token := os.Getenv("SUPERVISOR_TOKEN")
	if token == "" {
		return errors.New("SUPERVISOR_TOKEN nicht gesetzt")
	}
	req, _ := http.NewRequest("GET", supervisorURL+path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("supervisor %s: HTTP %d %s", path, resp.StatusCode, bytes.TrimSpace(body))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// ---------------------------------------------------------------- MQTT

type mqttCfg struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	SSL      bool   `json:"ssl"`
}

func mqttConfig(o Options) (mqttCfg, error) {
	if o.MQTTHost != "" {
		return mqttCfg{Host: o.MQTTHost, Port: o.MQTTPort, Username: o.MQTTUser, Password: o.MQTTPassword}, nil
	}
	var resp struct {
		Data mqttCfg `json:"data"`
	}
	if err := supervisorGet("/services/mqtt", &resp); err != nil {
		return mqttCfg{}, err
	}
	if resp.Data.Host == "" {
		return mqttCfg{}, errors.New("MQTT-Dienst liefert keinen Host")
	}
	return resp.Data, nil
}

type devState struct {
	dev       Device
	sensors   []sensorDef
	announced string // Sensor-Schlüssel der zuletzt gesendeten Discovery
	available bool
}

type mqttPublisher struct {
	client mqtt.Client
	broker string

	mu      sync.Mutex
	devices map[string]*devState
}

func newMQTTPublisher(cfg mqttCfg) (*mqttPublisher, error) {
	scheme := "tcp"
	if cfg.SSL {
		scheme = "ssl"
	}
	broker := fmt.Sprintf("%s://%s:%d", scheme, cfg.Host, cfg.Port)
	p := &mqttPublisher{broker: broker, devices: map[string]*devState{}}

	opts := mqtt.NewClientOptions().
		AddBroker(broker).
		SetClientID("ecoworthy-battery-addon").
		SetUsername(cfg.Username).
		SetPassword(cfg.Password).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(10*time.Second).
		SetWill(statusTopic, "offline", 1, true)
	opts.OnConnect = func(c mqtt.Client) {
		log.Printf("MQTT verbunden (%s)", broker)
		c.Publish(statusTopic, 1, true, "online")
		p.announceAll()
		// Discovery erneut senden, wenn Home Assistant neu startet
		c.Subscribe(haStatusTopic, 1, func(_ mqtt.Client, m mqtt.Message) {
			if string(m.Payload()) == "online" {
				p.announceAll()
			}
		})
	}
	opts.OnConnectionLost = func(_ mqtt.Client, err error) {
		log.Printf("MQTT Verbindung verloren: %v", err)
	}

	p.client = mqtt.NewClient(opts)
	t := p.client.Connect()
	if !t.WaitTimeout(15 * time.Second) {
		log.Printf("MQTT noch nicht verbunden, versuche es im Hintergrund weiter")
	} else if t.Error() != nil {
		return nil, t.Error()
	}
	return p, nil
}

func (p *mqttPublisher) Name() string { return "MQTT " + p.broker }

func availPayload(ok bool) string {
	if ok {
		return "online"
	}
	return "offline"
}

func (p *mqttPublisher) announceAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, ds := range p.devices {
		p.announce(ds)
	}
}

// announce sendet die Discovery-Konfiguration eines Geräts. Sie ist erst nach dem
// ersten erfolgreichen Auslesen bekannt, da Zell- und Fühleranzahl vom Akku abhängen.
// Aufruf nur mit p.mu gesperrt.
func (p *mqttPublisher) announce(ds *devState) {
	d := ds.dev
	device := map[string]any{
		"identifiers":  []string{"ecoworthy_" + d.ID},
		"name":         d.Name,
		"manufacturer": "ECO-WORTHY",
		"model":        d.Model,
	}
	if d.MAC != "" {
		device["connections"] = [][]string{{"bluetooth", strings.ToLower(d.MAC)}}
	}
	availability := []map[string]string{{"topic": statusTopic}, {"topic": availTopic(d)}}
	base := func(key, name string) map[string]any {
		return map[string]any{
			"name":              name,
			"unique_id":         "ecoworthy_" + d.ID + "_" + key,
			"default_entity_id": entityID(d, key),
			"state_topic":       stateTopic(d),
			"value_template":    "{{ value_json." + key + " }}",
			"availability":      availability,
			"availability_mode": "all",
			"device":            device,
		}
	}
	for _, s := range ds.sensors {
		cfg := base(s.Key, s.Name)
		if s.Unit != "" {
			cfg["unit_of_measurement"] = s.Unit
			cfg["suggested_display_precision"] = s.Precision
		}
		for k, val := range map[string]string{
			"device_class": s.DeviceClass, "state_class": s.StateClass,
			"icon": s.Icon, "entity_category": s.Category,
		} {
			if val != "" {
				cfg[k] = val
			}
		}
		if disabledByDefault[s.Key] {
			cfg["enabled_by_default"] = false
		}
		b, _ := json.Marshal(cfg)
		p.client.Publish(fmt.Sprintf("homeassistant/sensor/ecoworthy_%s/%s/config", d.ID, s.Key), 1, true, b)
	}
	// Status-Text (lädt / entlädt / Ruhe)
	cfg := base("state", "Status")
	cfg["icon"] = "mdi:battery-sync"
	b, _ := json.Marshal(cfg)
	p.client.Publish(fmt.Sprintf("homeassistant/sensor/ecoworthy_%s/state/config", d.ID), 1, true, b)
	p.client.Publish(availTopic(d), 1, true, availPayload(ds.available))
	ds.announced = sensorKeys(ds.sensors)
}

func (p *mqttPublisher) devState(d Device) *devState {
	ds, ok := p.devices[d.ID]
	if !ok {
		ds = &devState{dev: d, available: true}
		p.devices[d.ID] = ds
	}
	return ds
}

func (p *mqttPublisher) SetAvailable(d Device, ok bool) {
	p.mu.Lock()
	p.devState(d).available = ok
	p.mu.Unlock()
	p.client.Publish(availTopic(d), 1, true, availPayload(ok))
	log.Printf("%s: Sensoren %s", d.Name, map[bool]string{true: "wieder verfügbar", false: "als nicht verfügbar markiert"}[ok])
}

func (p *mqttPublisher) Publish(d Device, v Values) error {
	p.mu.Lock()
	ds := p.devState(d)
	ds.sensors = sensorList(d, v)
	if sensorKeys(ds.sensors) != ds.announced {
		p.announce(ds)
	}
	p.mu.Unlock()

	b, _ := json.Marshal(flatState(v))
	t := p.client.Publish(stateTopic(d), 1, true, b)
	if !t.WaitTimeout(10 * time.Second) {
		return errors.New("MQTT Publish Timeout")
	}
	return t.Error()
}

// ---------------------------------------------------------------- REST

type restPublisher struct {
	token   string
	created map[string]bool // per REST angelegte Entitäts-IDs
}

func newRESTPublisher() (*restPublisher, error) {
	token := os.Getenv("SUPERVISOR_TOKEN")
	if token == "" {
		return nil, errors.New("SUPERVISOR_TOKEN nicht gesetzt")
	}
	return &restPublisher{token: token, created: map[string]bool{}}, nil
}

func (p *restPublisher) Name() string              { return "Home Assistant REST-API" }
func (p *restPublisher) SetAvailable(Device, bool) {}

func (p *restPublisher) post(entity string, body any) error {
	p.created[entity] = true
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", supervisorURL+"/core/api/states/"+entity, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		return fmt.Errorf("%s: HTTP %d", entity, resp.StatusCode)
	}
	return nil
}

func (p *restPublisher) Publish(d Device, v Values) error {
	vals := flatState(v)
	for _, s := range sensorList(d, v) {
		attrs := map[string]any{"friendly_name": d.Name + " " + s.Name}
		for k, val := range map[string]string{
			"unit_of_measurement": s.Unit, "device_class": s.DeviceClass,
			"state_class": s.StateClass, "icon": s.Icon,
		} {
			if val != "" {
				attrs[k] = val
			}
		}
		if err := p.post(entityID(d, s.Key), map[string]any{"state": restState(vals[s.Key]), "attributes": attrs}); err != nil {
			return err
		}
	}
	return p.post(entityID(d, "state"), map[string]any{
		"state":      vals["state"],
		"attributes": map[string]any{"friendly_name": d.Name + " Status", "icon": "mdi:battery-sync"},
	})
}

// restState: fehlender Wert → „unknown“ (wie in HA üblich)
func restState(v any) any {
	if v == nil {
		return "unknown"
	}
	return v
}

// removeStates löscht alle per REST angelegten Zustände wieder (beim Wechsel zu MQTT).
// Zustände von Entitäten, die schon per MQTT registriert sind, schreibt MQTT sofort neu.
func (p *restPublisher) removeStates() {
	n := 0
	for entity := range p.created {
		req, _ := http.NewRequest("DELETE", supervisorURL+"/core/api/states/"+entity, nil)
		req.Header.Set("Authorization", "Bearer "+p.token)
		resp, err := httpClient.Do(req)
		if err != nil {
			log.Printf("%s nicht entfernt: %v", entity, err)
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == 200 || resp.StatusCode == 404 {
			n++
		}
	}
	log.Printf("%d per REST angelegte Zustände entfernt", n)
	p.created = map[string]bool{}
}
