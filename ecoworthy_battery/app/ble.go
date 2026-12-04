package main

// Bluetooth LE über BlueZ (D-Bus). Im Add-on über host_dbus erreichbar,
// lokal einfach über den System-Bus des Rechners.

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	bluez        = "org.bluez"
	ifAdapter    = "org.bluez.Adapter1"
	ifDevice     = "org.bluez.Device1"
	ifGattChar   = "org.bluez.GattCharacteristic1"
	ifProps      = "org.freedesktop.DBus.Properties"
	ifObjManager = "org.freedesktop.DBus.ObjectManager"
	uuidRX       = "0000fff1-0000-1000-8000-00805f9b34fb"
	uuidTX       = "0000fff2-0000-1000-8000-00805f9b34fb"
	namePrefix   = "ECO-WORTHY"
)

const (
	callTimeout    = 10 * time.Second
	connectTimeout = 30 * time.Second
)

// call ruft eine BlueZ-Methode mit Zeitlimit auf, damit ein hängendes Gerät
// (z. B. am Rand der Reichweite) das Add-on nicht blockiert.
func call(o dbus.BusObject, d time.Duration, method string, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return o.CallWithContext(ctx, method, 0, args...)
}

// active enthält die Geräte, mit denen gerade eine eigene Verbindung besteht.
var active sync.Map

// shuttingDown verhindert beim Beenden neue Verbindungen (Live-Modus verbindet sonst neu).
var shuttingDown atomic.Bool

// DisconnectAll trennt alle eigenen Verbindungen (beim Beenden des Add-ons), sonst
// bliebe der Akku verbunden und für App und Add-on blockiert. Wartet, bis BlueZ
// das Trennen bestätigt (höchstens 5 s).
func DisconnectAll() {
	shuttingDown.Store(true)
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return
	}
	defer conn.Close()
	var wg sync.WaitGroup
	active.Range(func(k, _ any) bool {
		path := k.(dbus.ObjectPath)
		wg.Add(1)
		go func() {
			defer wg.Done()
			log.Printf("Trenne %s", path)
			dev := conn.Object(bluez, path)
			if err := call(dev, callTimeout, ifDevice+".Disconnect").Err; err != nil {
				log.Printf("Trennen %s: %v", path, err)
			}
			for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
				if v, err := dev.GetProperty(ifDevice + ".Connected"); err != nil || v.Value() == false {
					return
				}
				time.Sleep(100 * time.Millisecond)
			}
			log.Printf("%s meldet sich noch als verbunden", path)
		}()
		return true
	})
	wg.Wait()
}

type managedObjects map[dbus.ObjectPath]map[string]map[string]dbus.Variant

type bleReader struct {
	adapter string // z. B. hci0
	debug   bool
}

func devPath(adapter, mac string) dbus.ObjectPath {
	return dbus.ObjectPath("/org/bluez/" + adapter + "/dev_" + strings.ReplaceAll(strings.ToUpper(mac), ":", "_"))
}

func getObjects(conn *dbus.Conn) (managedObjects, error) {
	var objs managedObjects
	err := call(conn.Object(bluez, "/"), callTimeout, ifObjManager+".GetManagedObjects").Store(&objs)
	return objs, err
}

type foundDevice struct{ MAC, Name string }

// knownDevices listet alle BlueZ-Geräte des Adapters, deren Name mit „ECO-WORTHY“
// beginnt (bzw. die angegebene MAC haben).
func (r *bleReader) knownDevices(objs managedObjects, mac string) []foundDevice {
	prefix := "/org/bluez/" + r.adapter + "/dev_"
	var out []foundDevice
	for path, ifs := range objs {
		dev, ok := ifs[ifDevice]
		if !ok || !strings.HasPrefix(string(path), prefix) {
			continue
		}
		addr, _ := dev["Address"].Value().(string)
		name, _ := dev["Name"].Value().(string)
		if (mac != "" && strings.EqualFold(addr, mac)) || (mac == "" && strings.HasPrefix(name, namePrefix)) {
			out = append(out, foundDevice{strings.ToUpper(addr), name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MAC < out[j].MAC })
	return out
}

func (r *bleReader) checkAdapter(conn *dbus.Conn) (managedObjects, error) {
	objs, err := getObjects(conn)
	if err != nil {
		return nil, fmt.Errorf("BlueZ nicht erreichbar: %w", err)
	}
	if _, ok := objs[dbus.ObjectPath("/org/bluez/"+r.adapter)]; !ok {
		return nil, fmt.Errorf("Bluetooth-Adapter %s nicht gefunden", r.adapter)
	}
	return objs, nil
}

// scan lässt BlueZ bis zu d lang suchen und bricht ab, sobald done() true liefert.
func (r *bleReader) scan(conn *dbus.Conn, d time.Duration, done func(managedObjects) bool) {
	adapter := conn.Object(bluez, dbus.ObjectPath("/org/bluez/"+r.adapter))
	if err := call(adapter, callTimeout, ifAdapter+".StartDiscovery").Err; err != nil {
		log.Printf("StartDiscovery: %v (läuft evtl. schon)", err)
	} else {
		defer call(adapter, callTimeout, ifAdapter+".StopDiscovery")
	}
	for end := time.Now().Add(d); time.Now().Before(end); {
		time.Sleep(200 * time.Millisecond)
		if objs, err := getObjects(conn); err == nil && done != nil && done(objs) {
			return
		}
	}
}

// Discover sucht alle ECO-WORTHY-Akkus in Reichweite.
func (r *bleReader) Discover(d time.Duration) ([]foundDevice, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, fmt.Errorf("D-Bus: %w", err)
	}
	defer conn.Close()
	if _, err := r.checkAdapter(conn); err != nil {
		return nil, err
	}
	r.scan(conn, d, nil)
	objs, err := getObjects(conn)
	if err != nil {
		return nil, err
	}
	return r.knownDevices(objs, ""), nil
}

// locate stellt sicher, dass BlueZ den Akku kennt; ein nicht gepairtes Gerät
// verschwindet nach dem Trennen aus BlueZ, deshalb wird bei Bedarf kurz gescannt.
func (r *bleReader) locate(conn *dbus.Conn, mac string) error {
	objs, err := r.checkAdapter(conn)
	if err != nil {
		return err
	}
	if len(r.knownDevices(objs, mac)) > 0 {
		return nil
	}
	found := false
	r.scan(conn, 15*time.Second, func(o managedObjects) bool {
		found = len(r.knownDevices(o, mac)) > 0
		return found
	})
	if !found {
		return fmt.Errorf("Akku %s nicht gefunden (außer Reichweite oder anderweitig verbunden?)", mac)
	}
	return nil
}

// Read verbindet sich mit dem Akku, holt einen A1- und einen A2-Rahmen und trennt wieder.
func (r *bleReader) Read(mac string) (Values, error) {
	var out Values
	err := r.session(context.Background(), mac, func(v Values) bool {
		out = v
		return false
	})
	return out, err
}

// Stream hält die Verbindung und ruft onSample für jeden neuen Datensatz auf
// (das BMS sendet etwa alle 0,2–0,5 s), bis ctx endet oder die Verbindung abreißt.
func (r *bleReader) Stream(ctx context.Context, mac string, onSample func(Values)) error {
	return r.session(ctx, mac, func(v Values) bool {
		onSample(v)
		return true
	})
}

// silenceTimeout: so lange ohne gültigen Rahmen gilt ein laufender Datenstrom als abgerissen.
const silenceTimeout = 10 * time.Second

// session verbindet sich, startet den Datenstrom und liefert dekodierte Werte an
// onSample, bis onSample false zurückgibt, ctx endet oder ein Fehler auftritt.
func (r *bleReader) session(ctx context.Context, mac string, onSample func(Values) bool) (retErr error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return fmt.Errorf("D-Bus: %w", err)
	}
	defer conn.Close()

	if err := r.locate(conn, mac); err != nil {
		return err
	}
	path := devPath(r.adapter, mac)
	dev := conn.Object(bluez, path)

	// Hält schon ein anderer Prozess auf diesem Rechner die Verbindung (z. B. eine
	// HA-Integration), wird sie mitbenutzt. Scheitert das Lesen dabei, wird getrennt,
	// damit eine hängengebliebene Verbindung beim nächsten Mal neu aufgebaut wird.
	if v, err := dev.GetProperty(ifDevice + ".Connected"); err == nil && v.Value() == true {
		log.Printf("Akku %s ist bereits verbunden – Verbindung wird mitbenutzt", mac)
		defer func() {
			if retErr != nil {
				call(dev, callTimeout, ifDevice+".Disconnect")
			}
		}()
	} else {
		if shuttingDown.Load() {
			return errors.New("Add-on wird beendet")
		}
		active.Store(path, true)
		defer func() {
			call(dev, callTimeout, ifDevice+".Disconnect")
			active.Delete(path)
		}()
		for attempt := 1; ; attempt++ {
			err = call(dev, connectTimeout, ifDevice+".Connect").Err
			if err == nil {
				break
			}
			if attempt == 2 {
				return fmt.Errorf("Verbindung fehlgeschlagen (ECO-WORTHY-App offen?): %w", err)
			}
			time.Sleep(2 * time.Second)
		}
	}

	resolved := false
	for i := 0; i < 50 && !resolved; i++ {
		if v, err := dev.GetProperty(ifDevice + ".ServicesResolved"); err == nil && v.Value() == true {
			resolved = true
		} else {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if !resolved {
		return errors.New("GATT-Dienste nicht aufgelöst")
	}

	objs, err := getObjects(conn)
	if err != nil {
		return err
	}
	var rxPath, txPath dbus.ObjectPath
	for p, ifs := range objs {
		ch, ok := ifs[ifGattChar]
		if !ok || !strings.HasPrefix(string(p), string(path)+"/") {
			continue
		}
		switch uuid, _ := ch["UUID"].Value().(string); uuid {
		case uuidRX:
			rxPath = p
		case uuidTX:
			txPath = p
		}
	}
	if rxPath == "" || txPath == "" {
		return errors.New("Charakteristiken fff1/fff2 nicht gefunden – kein ECO-WORTHY BW02-BMS?")
	}

	// Benachrichtigungen von fff1 und Verbindungsstatus des Geräts abonnieren
	for _, p := range []dbus.ObjectPath{rxPath, path} {
		if err := conn.AddMatchSignal(dbus.WithMatchObjectPath(p),
			dbus.WithMatchInterface(ifProps), dbus.WithMatchMember("PropertiesChanged")); err != nil {
			return err
		}
	}
	sig := make(chan *dbus.Signal, 256)
	conn.Signal(sig)

	rx, tx := conn.Object(bluez, rxPath), conn.Object(bluez, txPath)
	if r.debug {
		log.Printf("verbunden, RX %s, TX %s", rxPath, txPath)
	}
	if err := call(rx, callTimeout, ifGattChar+".StartNotify").Err; err != nil {
		return fmt.Errorf("StartNotify: %w", err)
	}
	defer call(rx, callTimeout, ifGattChar+".StopNotify")
	// Start-Befehle senden. Das BMS reagiert nicht immer auf den ersten Versuch:
	// wie aiobmsble mit wachsender Wartezeit wiederholen und dabei zwischen Schreiben
	// mit und ohne Bestätigung wechseln, bis der erste gültige Rahmen kommt.
	sendInit := func(attempt int) {
		mode := []string{"request", "command"}[attempt%2]
		if r.debug {
			log.Printf("Start-Befehle (Versuch %d, %s)", attempt+1, mode)
		}
		for _, cmd := range initCmds {
			opts := map[string]dbus.Variant{"type": dbus.MakeVariant(mode)}
			if err := call(tx, callTimeout, ifGattChar+".WriteValue", cmd, opts).Err; err != nil {
				log.Printf("Start-Befehl (%s): %v", mode, err)
			}
		}
	}

	macBytes, _ := hex.DecodeString(strings.ReplaceAll(mac, ":", ""))
	var lastA1, lastA2 []byte
	notifies, attempt := 0, 0
	streaming, delivered := false, false
	const maxAttempts = 8
	sendInit(attempt)
	retry := time.NewTimer(time.Second)
	defer retry.Stop()
	lastFrame := time.Now()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case s := <-sig:
			if s.Path == path { // Verbindungsstatus
				if len(s.Body) >= 2 {
					changed, _ := s.Body[1].(map[string]dbus.Variant)
					if c, ok := changed["Connected"]; ok && c.Value() == false {
						return errors.New("Verbindung zum Akku abgerissen")
					}
				}
				continue
			}
			if r.debug && !streaming {
				log.Printf("Signal %s %s", s.Path, s.Name)
			}
			if s.Path != rxPath || len(s.Body) < 2 {
				continue
			}
			changed, _ := s.Body[1].(map[string]dbus.Variant)
			d, ok := changed["Value"].Value().([]byte)
			if !ok {
				continue
			}
			notifies++
			if r.debug && !streaming {
				log.Printf("RX %x", d)
			}
			switch checkFrame(d, macBytes) {
			case frameA1:
				lastA1 = d
			case frameA2:
				lastA2 = d
			default:
				continue
			}
			lastFrame = time.Now()
			if !streaming {
				streaming = true
				retry.Reset(time.Second) // ab jetzt nur noch Ausfall-Überwachung
			}
			// Erster Datensatz, sobald beide Rahmen da sind; danach bei jedem neuen A1
			// (Spannung und Strom stehen im A1-Rahmen)
			if lastA1 != nil && lastA2 != nil && (!delivered || d[6] == frameA1) {
				delivered = true
				v, err := decode(lastA1, lastA2)
				if err != nil {
					return err
				}
				if !onSample(v) {
					return nil
				}
			}
		case <-retry.C:
			if streaming {
				if time.Since(lastFrame) > silenceTimeout {
					return fmt.Errorf("Datenstrom abgerissen (%s ohne gültigen Rahmen)", silenceTimeout)
				}
				retry.Reset(time.Second)
				continue
			}
			if attempt >= maxAttempts-1 {
				return fmt.Errorf("keine gültigen Daten vom BMS empfangen (Timeout, %d Benachrichtigungen)", notifies)
			}
			attempt++
			sendInit(attempt)
			retry.Reset(time.Duration(min(1<<(attempt/2), 4)) * time.Second)
		}
	}
}
