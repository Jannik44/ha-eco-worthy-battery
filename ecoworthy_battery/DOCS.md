# ECO-WORTHY Battery

Liest ECO-WORTHY LiFePO4-Akkus mit Bluetooth-BMS („BW 02/0B“, Bluetooth-Name `ECO-WORTHY 0B_xxxx`) über den Bluetooth-Adapter des Home-Assistant-Hosts aus und stellt pro Akku ein Gerät bereit:

| Entität | Einheit |
|---|---|
| `sensor.ecoworthy_<name>_soc` – Ladestand | % |
| `sensor.ecoworthy_<name>_voltage` – Spannung | V |
| `sensor.ecoworthy_<name>_current` – Strom (+ = Laden, − = Entladen) | A |
| `sensor.ecoworthy_<name>_power` – Leistung | W |
| `sensor.ecoworthy_<name>_remaining` – Restkapazität | Ah |
| `sensor.ecoworthy_<name>_energy` – Energieinhalt | kWh |
| `sensor.ecoworthy_<name>_state` – Status (lädt / entlädt / Ruhe) | |
| `sensor.ecoworthy_<name>_cell_1` … – Zellspannungen | V |
| `sensor.ecoworthy_<name>_cell_delta` – Zellendrift (höchste − niedrigste Zelle) | mV |
| `sensor.ecoworthy_<name>_temp_1` … – Temperaturen (unbelegte Fühler entfallen) | °C |
| `sensor.ecoworthy_<name>_soh` – Gesundheit (Diagnose) | % |
| `sensor.ecoworthy_<name>_capacity` – Nennkapazität (Diagnose) | Ah |
| `sensor.ecoworthy_<name>_problem` – Fehlercode, 0 = alles ok (Diagnose) | |

`<name>` ist der eingestellte Name (z. B. „Akku 1“ → `akku_1`) oder, bei automatischer Suche, das Ende des Bluetooth-Namens (`ECO-WORTHY 0B_DF6A` → `df6a`).

## Voraussetzungen

- Ein Bluetooth-Adapter **im Home-Assistant-Host** (eingebaut oder USB). Bluetooth-Proxys (ESPHome, Shelly) kann ein Add-on nicht nutzen.
- Der Akku erlaubt nur **eine** Bluetooth-Verbindung gleichzeitig. Das Add-on verbindet sich nur für wenige Sekunden pro Abfrage; ist in dem Moment die ECO-WORTHY-App verbunden, schlägt die Abfrage fehl und wird beim nächsten Intervall wiederholt.
- Reichweite: unter etwa −85 dBm wird die Verbindung unzuverlässig. Dann hilft ein USB-Adapter an einem Verlängerungskabel näher am Akku.

## Wie die Werte nach Home Assistant kommen

- **MQTT (empfohlen):** Ist das Mosquitto-Add-on mit der MQTT-Integration eingerichtet, wird es automatisch genutzt. Jeder Akku erscheint per MQTT-Discovery als eigenes Gerät mit eindeutigen IDs (umbenennbar, Statistik/Langzeitdaten funktionieren). Werte werden „retained“ gesendet und überstehen einen HA-Neustart.
- **Ohne MQTT:** Fallback über die Home-Assistant-REST-API. Die Sensoren funktionieren, haben aber keine eindeutige ID und sind bis zur nächsten Abfrage nach einem HA-Neustart unbekannt.

Ist ein Akku nicht erreichbar, bleiben die letzten Werte stehen; nach 5 Minuten ohne Daten (bzw. 5 Intervallen) werden seine Sensoren als „nicht verfügbar“ markiert. Fehler stehen im Add-on-Log.

## Optionen

- `batteries` – Liste aus `mac` und optional `name`. Leer lassen, dann sucht das Add-on beim Start 15 s lang nach allen Geräten, deren Name mit „ECO-WORTHY“ beginnt. Kommt später ein Akku dazu, das Add-on neu starten oder die Liste ausfüllen. Die MAC steht im Log, in der ECO-WORTHY-App oder unter *Einstellungen → Geräte & Dienste → Bluetooth*.
- `pack` – fasst alle Akkus zusätzlich zum Gerät **ECO-WORTHY Akkupack** (`sensor.ecoworthy_pack_*`) zusammen:
  - `series` (in Reihe, z. B. 2 × 12 V = 24 V): Spannung, Leistung und Energieinhalt werden addiert, Ladestand und Restkapazität sind die des schwächsten Akkus, der Strom ist der Mittelwert.
  - `parallel`: Strom, Kapazität, Restkapazität und Energieinhalt werden addiert, die Spannung gemittelt, der Ladestand nach Kapazität gewichtet.
  - `none` (Standard): kein Pack-Gerät.
  
  Pack-Werte werden nur gesendet, wenn in einem Durchlauf alle Akkus gelesen werden konnten. Die Zellendrift des Packs ist die Spanne über alle Zellen aller Akkus – bei unterschiedlich geladenen Akkus also größer als bei den einzelnen Akkus.
- `adapter` – BlueZ-Adapter, normalerweise `hci0`. Bei mehreren Adaptern z. B. `hci1`.
- `scan_interval` – Abfrageintervall in Sekunden (mindestens 10). Eine Abfrage dauert je Akku etwa 5–15 s.
- `mqtt_*` – nur nötig für einen externen Broker.

## Protokoll

BMS „BW 02/0B“ nach [aiobmsble](https://github.com/patman15/aiobmsble) (`ecoworthy_bms.py`):

1. Verbinden, Benachrichtigungen auf `fff1` einschalten
2. Zwei Start-Befehle auf `fff2` schreiben:
   `ff 08 02 00 0b 01 00 64 01 ff ff ff ff ff ff ff 00 2d` und
   `ff 08 02 00 0b 01 00 14 01 ff ff ff ff ff ff ff 65 ef`.
   Das BMS ignoriert den ersten Versuch direkt nach dem Verbinden oft. Deshalb wird wiederholt (1, 1, 2, 2, 4 … s, abwechselnd mit und ohne Schreibbestätigung), bis Daten kommen.
3. Das BMS sendet dann laufend zwei Rahmen: `[6 Byte MAC] [A1|A2] … [CRC16-Modbus LE]`
   - A1: SOC `[14]`, SOH `[16]`, Spannung `[18]` /100, Strom `[20]` signed /10, Nennkapazität `[24]` /100, Fehlercode `[49]`
   - A2: Zellanzahl `[12]`, Zellspannungen ab `[14]` in mV, Fühleranzahl `[78]`, Temperaturen ab `[80]` signed /10 (`-1000` = unbelegt)
4. Trennen.

Die Strom-Auflösung beträgt 0,1 A (Variante mit MAC-Präfix).

## Lokal testen

Auf jedem Linux-Rechner mit BlueZ:

```bash
cd ecoworthy_battery/app
go run . -once -options /dev/null                  # alle Akkus suchen und einmal auslesen
go run . -once -options /dev/null -pack series     # inkl. Pack-Werten
go run . -once -options /dev/null -mac C1:06:0D:2E:3D:7E -debug   # Rohrahmen anzeigen
go test ./...                                      # Dekodierung gegen echte Rahmen prüfen
```
