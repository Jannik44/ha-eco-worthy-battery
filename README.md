<div align="center">

# 🔋 ECO-WORTHY Battery for Home Assistant

**State of charge, voltage, current, cell voltages and temperatures of your ECO-WORTHY LiFePO4 batteries – via Bluetooth, right in Home Assistant.**

![Version](https://img.shields.io/badge/version-1.4.2-blue)
![Architectures](https://img.shields.io/badge/arch-aarch64%20%7C%20amd64-informational)
![Go](https://img.shields.io/badge/Go-1.23-00ADD8?logo=go&logoColor=white)
![Bluetooth LE](https://img.shields.io/badge/Bluetooth-LE-0082FC?logo=bluetooth&logoColor=white)
![MQTT Discovery](https://img.shields.io/badge/MQTT-Discovery-660066?logo=mqtt&logoColor=white)

[![Add repository to Home Assistant](https://my.home-assistant.io/badges/supervisor_add_addon_repository.svg)](https://my.home-assistant.io/redirect/supervisor_add_addon_repository/?repository_url=https%3A%2F%2Fgithub.com%2FJannik44%2Fha-eco-worthy-battery)

</div>

---

## 📊 Sensors

One device per battery – `<name>` is the configured name (e.g. `akku_1`) or the last part of the Bluetooth name (`ECO-WORTHY 0B_DF6A` → `df6a`).

| | Sensor | Entity | Unit |
|:-:|---|---|:-:|
| 🔋 | State of charge | `sensor.ecoworthy_<name>_soc` | % |
| ⚡ | Voltage | `sensor.ecoworthy_<name>_voltage` | V |
| 🔌 | Current (+ = charging) | `sensor.ecoworthy_<name>_current` | A |
| 💡 | Power | `sensor.ecoworthy_<name>_power` | W |
| ⏳ | Remaining capacity | `sensor.ecoworthy_<name>_remaining` | Ah |
| 🗄️ | Stored energy (remaining Ah × nominal 12.8 V) | `sensor.ecoworthy_<name>_energy` | kWh |
| 🔄 | Status (`lädt` / `entlädt` / `Ruhe`) | `sensor.ecoworthy_<name>_state` | |
| ⬆️ | Energy charged (total) | `sensor.ecoworthy_<name>_energy_in` | kWh |
| ⬇️ | Energy discharged (total) | `sensor.ecoworthy_<name>_energy_out` | kWh |
| 🔄 | Full cycles (each discharged Ah ÷ full capacity at that time) | `sensor.ecoworthy_<name>_full_cycles` | |
| ⏱️ | Time until full *(unknown when not charging)* | `sensor.ecoworthy_<name>_charge_time` | min |
| ⌛ | Time until empty *(unknown when not discharging)* | `sensor.ecoworthy_<name>_runtime` | min |
| 🔋 | Full at *(timestamp, unknown when not charging)* | `sensor.ecoworthy_<name>_full_at` | |
| 🪫 | Empty at *(timestamp, unknown when not discharging)* | `sensor.ecoworthy_<name>_empty_at` | |
| 🧩 | Cell 1…n | `sensor.ecoworthy_<name>_cell_1` … | V |
| ⚖️ | Cell drift (max − min) | `sensor.ecoworthy_<name>_cell_delta` | mV |
| 🌡️ | Temperature 1…n | `sensor.ecoworthy_<name>_temp_1` … | °C |
| ❤️ | State of health *(diagnostic)* | `sensor.ecoworthy_<name>_soh` | % |
| 📦 | Full capacity, learned by the BMS *(diagnostic)* | `sensor.ecoworthy_<name>_capacity` | Ah |
| ⚠️ | Error code *(diagnostic, 0 = OK)* | `sensor.ecoworthy_<name>_problem` | |
| 🔁 | BMS register 0, not a cycle counter *(diagnostic, disabled by default)* | `sensor.ecoworthy_<name>_cycles` | |
| 🔒 | Charging enabled (`an` / `aus`) *(diagnostic)* | `sensor.ecoworthy_<name>_charge_enabled` | |
| 🔌 | Charger connected *(diagnostic)* | `sensor.ecoworthy_<name>_status_b` | |

With `pack: series` or `pack: parallel` an additional **ECO-WORTHY Akkupack** device (`sensor.ecoworthy_pack_*`) combines all batteries.

## ✨ Features

- **No extra hardware or cloud** – talks to the battery's built-in Bluetooth BMS directly through the host's BlueZ
- **Multiple batteries** – finds every `ECO-WORTHY …` battery in range automatically, or uses a fixed list
- **Battery pack** – e.g. 2 × 12 V in series = 24 V: total voltage, power, weakest SOC, stored energy
- **Energy dashboard ready** – total kWh charged / discharged counters, kept across restarts
- **Time until full / empty** – smoothed over 5 minutes, ready to use in automations
- **Poll or live mode** – connect briefly for each poll, or keep the connection and send fresh values every 4 s
- **MQTT discovery** – every battery shows up as its own device, renamable and with long-term statistics
- **Fallback without MQTT** – writes the values through the Home Assistant REST API
- **Doesn't hog the battery** (poll mode) – connects only for a few seconds per poll, so the ECO-WORTHY app keeps working in between
- **Small & fast** – a single static Go binary, no Python, no runtime dependencies

## 🚀 Installation

1. Click the button above **or** add it manually:
   *Settings → Add-ons → Add-on Store → ⋮ → Repositories* →
   enter `https://github.com/Jannik44/ha-eco-worthy-battery`
2. Select **ECO-WORTHY Battery** in the store and install it
   *(the add-on is built on your HA device the first time – this takes a few minutes)*
3. Check the options and hit **Start**

> 💡 For the best integration, set up the **Mosquitto broker** add-on and the **MQTT** integration – the add-on uses them automatically.

> ⚠️ The add-on needs a Bluetooth adapter **in the Home Assistant host** (built-in or USB). ESPHome or Shelly Bluetooth proxies can't be used by add-ons.

## ⚙️ Configuration

```yaml
batteries:            # empty = find all "ECO-WORTHY …" batteries automatically
  - mac: C1:06:0D:2E:3D:7E
    name: Akku 1      # optional → sensor.ecoworthy_akku_1_*
  - mac: C0:D1:1F:F5:9B:3B
    name: Akku 2
pack: series          # none | series | parallel
mode: poll            # poll | live
scan_interval: 30     # poll mode: polling interval in seconds
live_interval: 4      # live mode: send interval in seconds
adapter: hci0         # Bluetooth adapter of the host
# optional, only for an external MQTT broker:
# mqtt_host: 192.168.0.10
# mqtt_port: 1883
# mqtt_user: user
# mqtt_password: secret
```

## 🔁 Poll or live?

| | `poll` (default) | `live` |
|---|---|---|
| Connection | a few seconds per poll | permanent |
| Updates in HA | every `scan_interval` (30 s) | every `live_interval` (4 s) |
| Energy counters | integrated every 30 s | integrated from every reading (~0.5 s) |
| ECO-WORTHY app | works between polls | **can't connect** (only one connection allowed) |

In live mode the add-on reconnects automatically if the connection drops. To use the app, stop the add-on briefly.

## ⚡ Energy dashboard

*Settings → Dashboards → Energy → Battery systems → Add battery system*:

- **Energy going in to the battery:** `sensor.ecoworthy_pack_energy_in`
- **Energy coming out of the battery:** `sensor.ecoworthy_pack_energy_out`

Use **either** the pack **or** the individual batteries – not both, otherwise everything is counted twice.

The BMS has no energy counters of its own; the add-on integrates voltage × current over time and stores the totals in `/data/counters.json`.
The BMS only measures the **net** current: charging with 10 A while a fridge draws 4 A shows up as 6 A charged.

## ⏱️ Time until full / empty

Calculated from the remaining capacity and the current, smoothed over 5 minutes so short load peaks don't make the value jump.
The BMS reports the state of charge only in whole percent (3.14 Ah per step); between the steps the add-on counts the measured current, so the times stay steady instead of jumping back every percent.
`charge_time` / `full_at` are only set while charging, `runtime` / `empty_at` only while discharging – otherwise they are *unknown*, so no outdated time is left behind (below 0.5 A all four are *unknown*).
`full_at` and `empty_at` are timestamps (rounded to the minute): Home Assistant shows them like "in 7 hours", and they work as a time trigger.
For a series pack, charging ends when the **fullest** battery is full and discharging when the **emptiest** one is empty – the pack values take that into account.
Near the end of charging the current of LiFePO4 batteries drops, so the last minutes of `charge_time` are optimistic.

Example automation:

```yaml
triggers:
  - trigger: numeric_state
    entity_id: sensor.ecoworthy_pack_runtime
    below: 120
actions:
  - action: notify.notify
    data:
      message: "Battery empty in less than 2 hours"
```

Or with the timestamp, e.g. 30 minutes before the pack is full:

```yaml
triggers:
  - trigger: time
    at:
      entity_id: sensor.ecoworthy_pack_full_at
      offset: "-00:30:00"
```

## 🔧 How it works

```
┌────────────────────┐  D-Bus  ┌──────────┐   BLE   ┌─────────────────────┐
│      HA add-on     │ ──────► │  BlueZ   │ ──────► │ ECO-WORTHY battery  │
│ ecoworthy_battery  │ ◄────── │  (host)  │ ◄────── │   BMS "BW 02/0B"    │
└─────────┬──────────┘         └──────────┘ A1 / A2 └─────────────────────┘
          │ MQTT discovery / REST API
          ▼
┌────────────────────┐
│   Home Assistant   │
└────────────────────┘
```

Each poll connects to the battery, subscribes to characteristic `fff1`, sends two start commands to `fff2`
and waits for the two data frames **A1** (SOC, SOH, voltage, current, capacity, error code) and
**A2** (cell voltages, temperatures). Every frame carries the battery's MAC and a CRC16/Modbus checksum.
The BMS doesn't always react to the first start command, so it is repeated with a growing delay until data arrives.
In poll mode the connection is closed again afterwards; in live mode it stays open and every new A1 frame is a reading.

If a battery can't be reached, the last values are kept; after 5 minutes without data (1 minute in live mode) its sensors become *unavailable*.

## 🩺 Troubleshooting

| Log message | Cause |
|---|---|
| `Bluetooth-Adapter hci0 nicht gefunden` | No Bluetooth adapter in the host, or a different name – check *Settings → System → Hardware* |
| `Akku … nicht gefunden` | Out of range, or the ECO-WORTHY app / another integration is connected (only **one** connection at a time) |
| `Verbindung fehlgeschlagen` | Weak signal – move the adapter closer or use a USB adapter on an extension cable |
| `keine gültigen Daten vom BMS empfangen` | Connected, but the BMS didn't send – usually also a range problem |
| Error code `256`, charging enabled `aus` | Not an error: a cell reached 3.65 V and the BMS stops charging until it drops again – usually unbalanced cells at the top, which the BMS evens out slowly |
| `Kein MQTT verfügbar … Service not enabled` | Mosquitto runs but isn't registered with the Supervisor – restart the **Mosquitto broker** app. The add-on retries for 2 minutes, then uses the REST API and switches to MQTT by itself once it's available (checked every 5 minutes) |

## 🛠️ Development

Read the batteries once on any Linux machine with BlueZ (without Home Assistant):

```bash
cd ecoworthy_battery/app && go run . -once -options /dev/null
```

Without a battery in reach (or while Home Assistant is using it): `-simulate` generates two simulated batteries.

Useful flags: `-mac C1:06:0D:2E:3D:7E,C0:D1:1F:F5:9B:3B`, `-pack series`, `-adapter hci1`, `-json`, `-debug` (raw frames).
Without `-once` it runs like the add-on, e.g. `-mode live -interval 4 -state /tmp/counters.json` with an options file that sets `mqtt_host`.

Protocol based on [aiobmsble](https://github.com/patman15/aiobmsble) (`ecoworthy_bms.py`, Apache-2.0).
If you'd rather use a full integration instead of an add-on: [BMS_BLE-HA](https://github.com/patman15/BMS_BLE-HA) supports these batteries too.

More details: [ecoworthy_battery/DOCS.md](ecoworthy_battery/DOCS.md)

## 📄 License

[PolyForm Noncommercial 1.0.0](LICENSE) – free for private and other non-commercial use. Commercial use (e.g. selling it, or using it in a commercial product or service) requires my written permission – please [open an issue](https://github.com/Jannik44/ha-eco-worthy-battery/issues) to ask.
