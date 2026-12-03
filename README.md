<div align="center">

# 🔋 ECO-WORTHY Battery for Home Assistant

**State of charge, voltage, current, cell voltages and temperatures of your ECO-WORTHY LiFePO4 batteries – via Bluetooth, right in Home Assistant.**

![Version](https://img.shields.io/badge/version-1.0.0-blue)
![Architectures](https://img.shields.io/badge/arch-aarch64%20%7C%20amd64%20%7C%20armv7-informational)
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
| 🗄️ | Stored energy | `sensor.ecoworthy_<name>_energy` | kWh |
| 🔄 | Status (`lädt` / `entlädt` / `Ruhe`) | `sensor.ecoworthy_<name>_state` | |
| 🧩 | Cell 1…n | `sensor.ecoworthy_<name>_cell_1` … | V |
| ⚖️ | Cell drift (max − min) | `sensor.ecoworthy_<name>_cell_delta` | mV |
| 🌡️ | Temperature 1…n | `sensor.ecoworthy_<name>_temp_1` … | °C |
| ❤️ | State of health *(diagnostic)* | `sensor.ecoworthy_<name>_soh` | % |
| 📦 | Design capacity *(diagnostic)* | `sensor.ecoworthy_<name>_capacity` | Ah |
| ⚠️ | Error code *(diagnostic, 0 = OK)* | `sensor.ecoworthy_<name>_problem` | |

With `pack: series` or `pack: parallel` an additional **ECO-WORTHY Akkupack** device (`sensor.ecoworthy_pack_*`) combines all batteries.

## ✨ Features

- **No extra hardware or cloud** – talks to the battery's built-in Bluetooth BMS directly through the host's BlueZ
- **Multiple batteries** – finds every `ECO-WORTHY …` battery in range automatically, or uses a fixed list
- **Battery pack** – e.g. 2 × 12 V in series = 24 V: total voltage, power, weakest SOC, stored energy
- **MQTT discovery** – every battery shows up as its own device, renamable and with long-term statistics
- **Fallback without MQTT** – writes the values through the Home Assistant REST API
- **Doesn't hog the battery** – connects only for a few seconds per poll, so the ECO-WORTHY app keeps working in between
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
adapter: hci0         # Bluetooth adapter of the host
scan_interval: 30     # polling interval in seconds
# optional, only for an external MQTT broker:
# mqtt_host: 192.168.0.10
# mqtt_port: 1883
# mqtt_user: user
# mqtt_password: secret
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
Afterwards the connection is closed again.

If a battery can't be reached, the last values are kept; after 5 failed minutes its sensors become *unavailable*.

## 🩺 Troubleshooting

| Log message | Cause |
|---|---|
| `Bluetooth-Adapter hci0 nicht gefunden` | No Bluetooth adapter in the host, or a different name – check *Settings → System → Hardware* |
| `Akku … nicht gefunden` | Out of range, or the ECO-WORTHY app / another integration is connected (only **one** connection at a time) |
| `Verbindung fehlgeschlagen` | Weak signal – move the adapter closer or use a USB adapter on an extension cable |
| `keine gültigen Daten vom BMS empfangen` | Connected, but the BMS didn't send – usually also a range problem |
| `Kein MQTT verfügbar … REST-API` | No Mosquitto found, REST fallback active |

## 🛠️ Development

Read the batteries once on any Linux machine with BlueZ (without Home Assistant):

```bash
cd ecoworthy_battery/app && go run . -once -options /dev/null
```

Useful flags: `-mac C1:06:0D:2E:3D:7E,C0:D1:1F:F5:9B:3B`, `-pack series`, `-adapter hci1`, `-json`, `-debug` (raw frames).

Protocol based on [aiobmsble](https://github.com/patman15/aiobmsble) (`ecoworthy_bms.py`, Apache-2.0).
If you'd rather use a full integration instead of an add-on: [BMS_BLE-HA](https://github.com/patman15/BMS_BLE-HA) supports these batteries too.

More details: [ecoworthy_battery/DOCS.md](ecoworthy_battery/DOCS.md)
