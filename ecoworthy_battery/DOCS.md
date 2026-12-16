# ECO-WORTHY Battery

Liest ECO-WORTHY LiFePO4-Akkus mit Bluetooth-BMS („BW 02/0B“, Bluetooth-Name `ECO-WORTHY 0B_xxxx`) über den Bluetooth-Adapter des Home-Assistant-Hosts aus und stellt pro Akku ein Gerät bereit:

| Entität | Einheit |
|---|---|
| `sensor.ecoworthy_<name>_soc` – Ladestand | % |
| `sensor.ecoworthy_<name>_voltage` – Spannung | V |
| `sensor.ecoworthy_<name>_current` – Strom (+ = Laden, − = Entladen) | A |
| `sensor.ecoworthy_<name>_power` – Leistung | W |
| `sensor.ecoworthy_<name>_remaining` – Restkapazität | Ah |
| `sensor.ecoworthy_<name>_energy` – Energieinhalt (Restkapazität × Nennspannung 12,8 V) | kWh |
| `sensor.ecoworthy_<name>_state` – Status (lädt / entlädt / Ruhe) | |
| `sensor.ecoworthy_<name>_energy_in` – Energie geladen (Zähler) | kWh |
| `sensor.ecoworthy_<name>_energy_out` – Energie entladen (Zähler) | kWh |
| `sensor.ecoworthy_<name>_full_cycles` – Vollzyklen (entnommene Ah ÷ volle Kapazität) | |
| `sensor.ecoworthy_<name>_charge_time` – Restladezeit (nur beim Laden) | min |
| `sensor.ecoworthy_<name>_runtime` – Restlaufzeit (nur beim Entladen) | min |
| `sensor.ecoworthy_<name>_full_at` – Voll um (Zeitpunkt, nur beim Laden) | |
| `sensor.ecoworthy_<name>_empty_at` – Leer um (Zeitpunkt, nur beim Entladen) | |
| `sensor.ecoworthy_<name>_cell_1` … – Zellspannungen | V |
| `sensor.ecoworthy_<name>_cell_delta` – Zellendrift (höchste − niedrigste Zelle) | mV |
| `sensor.ecoworthy_<name>_temp_1` … – Temperaturen (unbelegte Fühler entfallen) | °C |
| `sensor.ecoworthy_<name>_soh` – Gesundheit (Diagnose) | % |
| `sensor.ecoworthy_<name>_capacity` – Volle Kapazität, vom BMS ermittelt (Diagnose) | Ah |
| `sensor.ecoworthy_<name>_problem` – Fehlercode, 0 = alles ok (Diagnose) | |
| `sensor.ecoworthy_<name>_cycles` – BMS-Register 0, **kein** Zyklenzähler (Diagnose, standardmäßig deaktiviert) | |
| `sensor.ecoworthy_<name>_charge_enabled` – Laden freigegeben (`an`/`aus`, Diagnose) | |
| `sensor.ecoworthy_<name>_status_b` – Ladegerät angeschlossen (`an`/`aus`, Diagnose) | |

`<name>` ist der eingestellte Name (z. B. „Akku 1“ → `akku_1`) oder, bei automatischer Suche, das Ende des Bluetooth-Namens (`ECO-WORTHY 0B_DF6A` → `df6a`).

## Voraussetzungen

- Ein Bluetooth-Adapter **im Home-Assistant-Host** (eingebaut oder USB). Bluetooth-Proxys (ESPHome, Shelly) kann ein Add-on nicht nutzen.
- Der Akku erlaubt nur **eine** Bluetooth-Verbindung gleichzeitig. Im Poll-Modus verbindet sich das Add-on nur für wenige Sekunden pro Abfrage; ist in dem Moment die ECO-WORTHY-App verbunden, schlägt die Abfrage fehl und wird beim nächsten Intervall wiederholt. Im Live-Modus ist der Akku dauerhaft belegt – für die App das Add-on kurz stoppen.
- Reichweite: unter etwa −85 dBm wird die Verbindung unzuverlässig. Dann hilft ein USB-Adapter an einem Verlängerungskabel näher am Akku.

## Wie die Werte nach Home Assistant kommen

- **MQTT (empfohlen):** Ist das Mosquitto-Add-on mit der MQTT-Integration eingerichtet, wird es automatisch genutzt. Jeder Akku erscheint per MQTT-Discovery als eigenes Gerät mit eindeutigen IDs (umbenennbar, Statistik/Langzeitdaten funktionieren). Werte werden „retained“ gesendet und überstehen einen HA-Neustart.
- **Wenn MQTT fehlt:** Meldet der Supervisor beim Start keinen MQTT-Dienst (`Service not enabled`), fragt das Add-on 2 Minuten lang erneut. Danach nutzt es die REST-API und prüft alle 5 Minuten, ob MQTT verfügbar geworden ist; dann wechselt es selbst und entfernt die per REST angelegten Zustände. Läuft Mosquitto, ist aber nicht beim Supervisor angemeldet, hilft ein Neustart der Mosquitto-App.
- **Ohne MQTT:** Fallback über die Home-Assistant-REST-API. Die Sensoren funktionieren, haben aber keine eindeutige ID und sind bis zur nächsten Abfrage nach einem HA-Neustart unbekannt.

Ist ein Akku nicht erreichbar, bleiben die letzten Werte stehen; nach 5 Minuten ohne Daten (bzw. 5 Intervallen, im Live-Modus 1 Minute) werden seine Sensoren als „nicht verfügbar“ markiert. Fehler stehen im Add-on-Log.

## Energiezähler und Energie-Dashboard

Das BMS hat keine eigenen Energiezähler. Das Add-on rechnet Spannung × Strom über die Zeit auf (Trapezregel, bei Vorzeichenwechsel am Nulldurchgang geteilt) und zählt positive Leistung als „geladen“, negative als „entladen“. Die Stände werden jede Minute und beim Beenden in `/data/counters.json` gespeichert und überstehen Neustarts und Updates.

- **Poll-Modus:** Integration im Abfrageintervall. Lücken bis `2 × scan_interval + 30 s` (mindestens 2 min) werden überbrückt, längere Ausfälle nicht mitgezählt.
- **Live-Modus:** Integration mit jedem Messwert (ca. alle 0,5 s), Lücken bis 30 s werden überbrückt.

Das BMS misst nur den **Netto**-Strom: Lädt die Solaranlage mit 10 A, während die Kühlbox 4 A zieht, zählen 6 A als „geladen“.

Im Energie-Dashboard unter *Batteriespeicher* entweder das Pack (`sensor.ecoworthy_pack_energy_in` / `_energy_out`) **oder** die einzelnen Akkus eintragen, nicht beides.

## Restladezeit und Restlaufzeit

- Restladezeit = (volle Kapazität − Restkapazität) ÷ Strom, Restlaufzeit = Restkapazität ÷ Strom, jeweils in Minuten.
- Der Strom wird dafür über 5 Minuten geglättet (exponentiell), damit Lastspitzen die Zeit nicht springen lassen. Nach dem Start des Add-ons ist der Wert daher erst nach einigen Minuten stabil.
- Das BMS meldet den SOC nur in ganzen Prozent (bei 314 Ah = 3,14 Ah pro Stufe). Zwischen den Stufen zählt das Add-on den gemessenen Strom mit und richtet sich bei jedem Stufenwechsel neu aus – sonst würde „Voll um“ minütlich weiterlaufen und alle paar Minuten zurückspringen.
- „Voll um“ / „Leer um“ sind dieselben Werte als Zeitpunkt (auf volle Minuten gerundet). Home Assistant zeigt sie relativ an („in 7 Stunden“), in Automationen funktionieren sie als Zeit-Auslöser (`trigger: time` mit `at: entity_id: …`, optional mit `offset`).
- Es ist immer nur das Paar zur aktuellen Richtung gesetzt: beim Laden Restladezeit und „Voll um“, beim Entladen Restlaufzeit und „Leer um“. Das jeweils andere Paar ist *unbekannt*, damit keine veraltete Zeit stehen bleibt.
- Unter 0,5 A (geglättet) gilt der Akku als in Ruhe; dann sind alle vier Werte *unbekannt*. Beim Laden ist die Restlaufzeit *unbekannt* und umgekehrt – in Automationen also auf einen Zahlenwert prüfen (z. B. `numeric_state` mit `below`).
- Pack in Reihe: Das Laden endet, wenn der **vollste** Akku voll ist (sein BMS trennt den Strang), das Entladen, wenn der **leerste** leer ist. Die Pack-Werte berücksichtigen das.
- Die Restkapazität stammt aus dem SOC (1 % = 3,14 Ah bei 314 Ah). Kurz vor voll sinkt der Ladestrom bei LiFePO4, die letzten Minuten der Restladezeit sind daher zu knapp geschätzt.

## Fehlercode 256 / Laden freigegeben

Erreicht eine Zelle 3,65 V, sperrt das BMS das Laden: Fehlercode `256`, „Laden freigegeben“ = `aus`, Strom 0 A. Sinkt die Zelle wieder, gibt es das Laden frei – das wiederholt sich, bis die Zellen angeglichen sind. Das ist kein Defekt, sondern der Überspannungsschutz; meist liegt eine Zelle oben etwas vor den anderen (Zellendrift). Das BMS gleicht das nur oben und langsam aus.
Bei Akkus in Reihe stoppt dabei der ganze Strang – der andere Akku bleibt dann unter 100 %. Abhilfe: Akkus einmal einzeln voll laden, Ladeschlussspannung des Ladegeräts etwas senken (z. B. 27,6–28,0 V bei 24 V).

## Ladegerät angeschlossen

Statusbit A1 `[37]` (Entität `…_status_b`), entspricht „Anschluss des Ladegeräts“ in der ECO-WORTHY-App. `an`, solange an den Anschlüssen ein Ladegerät Spannung anlegt – auch wenn kein Strom fließt, weil das BMS das Laden gerade sperrt (Fehlercode 256). Bestätigt durch Ab- und Anklemmen des Ladegeräts. Mit „Laden freigegeben“ zusammen sieht man so, ob der Akku laden *könnte* und ob er *darf*.

## Vollzyklen

Das BMS liefert keinen Zyklenzähler. Das Add-on zählt deshalb selbst: Es rechnet den Entladestrom über die Zeit auf und teilt jede entnommene Ah durch die volle Kapazität, die das BMS **in diesem Moment** meldet. Eine komplette Akkuladung entnommen = 1 Vollzyklus, egal ob am Stück oder in vielen Teilentladungen. Ändert das BMS seine Kapazität (Kalibrierung, später Alterung), gilt der neue Wert nur für die folgenden Entladungen: Der Zähler springt nicht und sinkt nie, und ein gealterter Akku sammelt pro entnommener Ah etwas schneller Zyklen. Laden zählt nicht mit. Der Stand wird mit den Energiezählern in `/data/counters.json` gespeichert. Beim Pack ist es das Mittel der Akkus.

Zählerstände von vor 1.4.0 enthalten noch keine Ah. Sie werden einmalig aus „Energie entladen“ geschätzt (÷ 3,26 V mittlere Zellspannung beim Entladen, gemessen an zwei Volltests). Zählerstände von vor 1.4.2 enthalten noch keine Zyklen; sie werden einmalig aus den entnommenen Ah und der aktuellen Kapazität übernommen.

Gezählt wird erst ab Installation des Add-ons; Zyklen davor kennt es nicht.

### Volle Kapazität und Kalibrierung

Der Kapazitätswert des BMS ist nicht fest. Neue Akkus melden die Nennkapazität (314 Ah). Nach einer kompletten Entladung bis zur Unterspannungsabschaltung und anschließendem Vollladen übernimmt das BMS die tatsächlich gemessene Kapazität (bei DF6A: 332,29 Ah, Dezember 2026). Danach rechnet es Ladestand und Restkapazität mit diesem Wert. Vor dieser Kalibrierung kann der Ladestand gegen Ende der Entladung deutlich danebenliegen (beobachtet: Sprung von 24 % auf 56 %, Abschaltung bei angezeigten 32 %).

### BMS-Register 0 ist kein Zyklenzähler

Register 0 des A1-Rahmens wurde anfangs für den Zyklenzähler gehalten. Es steht aber bei beiden Akkus konstant auf 8, auch nach zwei vollständigen Entladungen (je ~320 Ah) – wie die Modbus-Adresse des BMS im Rahmenkopf. Der Sensor heißt deshalb „BMS-Register 0 (kein Zyklenzähler)“ und bleibt standardmäßig deaktiviert; die Entitäts-ID `…_cycles` bleibt erhalten.

Versucht wurde auch, das BMS über das Bluetooth-Modul (BW02) direkt per Modbus abzufragen (Funktion 03 an Adresse 1 und 8, Register 0x1000–0x2000): Das Modul reicht Leseanfragen nicht durch, es kommen nur die üblichen A1/A2-Rahmen.

## Optionen

- `batteries` – Liste aus `mac` und optional `name`. Leer lassen, dann sucht das Add-on beim Start 15 s lang nach allen Geräten, deren Name mit „ECO-WORTHY“ beginnt. Kommt später ein Akku dazu, das Add-on neu starten oder die Liste ausfüllen. Die MAC steht im Log, in der ECO-WORTHY-App oder unter *Einstellungen → Geräte & Dienste → Bluetooth*.
- `pack` – fasst alle Akkus zusätzlich zum Gerät **ECO-WORTHY Akkupack** (`sensor.ecoworthy_pack_*`) zusammen:
  - `series` (in Reihe, z. B. 2 × 12 V = 24 V): Spannung, Leistung und Energieinhalt werden addiert, Ladestand und Restkapazität sind die des schwächsten Akkus, der Strom ist der Mittelwert.
  - `parallel`: Strom, Kapazität, Restkapazität und Energieinhalt werden addiert, die Spannung gemittelt, der Ladestand nach Kapazität gewichtet.
  - `none` (Standard): kein Pack-Gerät.
  
  Pack-Werte werden nur gesendet, wenn in einem Durchlauf alle Akkus gelesen werden konnten. Die Zellendrift des Packs ist die Spanne über alle Zellen aller Akkus – bei unterschiedlich geladenen Akkus also größer als bei den einzelnen Akkus.
- `mode` – `poll` (Standard): pro Abfrage kurz verbinden, die ECO-WORTHY-App bleibt dazwischen nutzbar. `live`: Verbindung zu allen Akkus halten und laufend mitlesen; bei Abbruch wird automatisch neu verbunden.
- `scan_interval` – Poll-Modus: Abfrageintervall in Sekunden (mindestens 10). Eine Abfrage dauert je Akku etwa 5–15 s.
- `live_interval` – Live-Modus: wie oft die Werte an Home Assistant gesendet werden (1–60 s, Standard 4 s). Home Assistant speichert jeden geänderten Wert; bei kleinen Intervallen wächst die Datenbank entsprechend (Standard-Aufbewahrung 10 Tage).
- `adapter` – BlueZ-Adapter, normalerweise `hci0`. Bei mehreren Adaptern z. B. `hci1`.
- `mqtt_*` – nur nötig für einen externen Broker.

## Protokoll

BMS „BW 02/0B“ nach [aiobmsble](https://github.com/patman15/aiobmsble) (`ecoworthy_bms.py`):

1. Verbinden, Benachrichtigungen auf `fff1` einschalten
2. Zwei Start-Befehle auf `fff2` schreiben:
   `ff 08 02 00 0b 01 00 64 01 ff ff ff ff ff ff ff 00 2d` und
   `ff 08 02 00 0b 01 00 14 01 ff ff ff ff ff ff ff 65 ef`.
   Das BMS ignoriert den ersten Versuch direkt nach dem Verbinden oft. Deshalb wird wiederholt (1, 1, 2, 2, 4 … s, abwechselnd mit und ohne Schreibbestätigung), bis Daten kommen.
3. Das BMS sendet dann laufend zwei Rahmen: `[6 Byte MAC] [A1|A2] … [CRC16-Modbus LE]`
   - Die Rahmen sind im Kern Modbus-RTU-Antworten (`08 03 44` bzw. `08 03 56` ab Byte 9: Adresse 8, Funktion 03, 68/86 Datenbytes), die Register beginnen bei Byte 12.
   - A1: Register 0 `[12]` (konstant 8, kein Zyklenzähler), SOC `[14]`, SOH `[16]`, Spannung `[18]` /100, Strom `[20]` signed /10, volle Kapazität `[24]` /100 (vom BMS gelernt), Fehlercode `[49]`, Laden freigegeben `[29]`, Ladegerät angeschlossen `[37]`, Strom fließt `[41]`
   - A2: Zellanzahl `[12]`, Zellspannungen ab `[14]` in mV, Fühleranzahl `[78]`, Temperaturen ab `[80]` signed /10 (`-1000` = unbelegt)
4. Poll-Modus: trennen. Live-Modus: verbunden bleiben; jeder neue A1-Rahmen ist ein Messwert. Kommen 10 s lang keine gültigen Rahmen, wird neu verbunden.

Die Strom-Auflösung beträgt 0,1 A (Variante mit MAC-Präfix).

## Lokal testen

Auf jedem Linux-Rechner mit BlueZ:

```bash
cd ecoworthy_battery/app
go run . -once -options /dev/null                  # alle Akkus suchen und einmal auslesen
go run . -once -options /dev/null -pack series     # inkl. Pack-Werten
go run . -once -options /dev/null -mac C1:06:0D:2E:3D:7E -debug   # Rohrahmen anzeigen
go run . -options optionen.json -mode live -state /tmp/counters.json  # Dauerbetrieb wie im Add-on (MQTT in optionen.json)
go test ./...                                      # Dekodierung gegen echte Rahmen prüfen
```
