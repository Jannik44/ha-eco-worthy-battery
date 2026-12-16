# Changelog

## 1.4.2
- Vollzyklen werden laufend mit der jeweils gültigen Kapazität aufaddiert statt alle entnommenen Ah durch die aktuelle Kapazität zu teilen. Ändert das BMS seine Kapazität (Kalibrierung, Alterung), springt der Zähler nicht mehr nachträglich und sinkt nie – sonst hielte Home Assistant das für einen Zähler-Reset

## 1.4.1
- „Nennkapazität“ heißt jetzt „Volle Kapazität (BMS)“: Das BMS lernt die tatsächliche Kapazität nach einer kompletten Entladung und anschließendem Vollladen (DF6A: 314 → 332,29 Ah). Ladestand, Energieinhalt und Vollzyklen rechnen mit diesem Wert. Entitäts-ID `…_capacity` bleibt

## 1.4.0
- Neu: „Vollzyklen“ – das Add-on zählt die entnommenen Ah und teilt sie durch die Nennkapazität (314 Ah entnommen = 1 Zyklus, auch über viele Teilentladungen). Bisherige Zählerstände werden einmalig aus „Energie entladen“ übernommen
- „Zyklen (unbestätigt)“ heißt jetzt „BMS-Register 0 (kein Zyklenzähler)“: Der Wert bleibt auch nach zwei vollständigen Entladungen konstant 8. Entitäts-ID `…_cycles` bleibt

## 1.3.2
- „Energieinhalt“ rechnet mit der Nennspannung (3,2 V je Zelle, 12,8 V je Akku) statt mit der gemessenen Spannung. Ein voller 314-Ah-Akku zeigt jetzt 4,02 kWh statt ~4,4 kWh (bei ~14 V Ladespannung war der Wert rund 10 % zu hoch)

## 1.3.1
- „Status B (unbestätigt)“ heißt jetzt „Ladegerät angeschlossen“: Das Bit ist an, solange ein Ladegerät Spannung anlegt – auch wenn das BMS das Laden gerade sperrt (entspricht „Anschluss des Ladegeräts“ in der ECO-WORTHY-App). Entitäts-ID `…_status_b` bleibt, damit der Verlauf erhalten bleibt

## 1.3.0
- Neu (Diagnose): „Laden freigegeben“ (an/aus) – „aus“, wenn das BMS das Laden sperrt, z. B. weil eine Zelle 3,65 V erreicht hat (Fehlercode 256)
- Neu (Diagnose): „Status B (unbestätigt)“ – ein weiteres Statusbit des BMS, Bedeutung noch unklar (Balancing aktiv oder Ladegerät erkannt?)

## 1.2.2
- Neue Option `debug`: schreibt die Rohdaten des BMS ins Log (zur Fehlersuche)

## 1.2.1
- Fix: „Voll um“ / „Leer um“ liefen jede Minute eine Minute weiter und sprangen alle ~11 min zurück. Ursache: das BMS meldet den SOC nur in ganzen Prozent (3,14 Ah pro Stufe), die Restkapazität blieb zwischen den Stufen stehen. Jetzt wird zwischen den Stufen der gemessene Strom aufintegriert und bei jedem Stufenwechsel neu ausgerichtet – die Zeiten bleiben stabil (nach dem Start bis zur ersten Stufe ±½ %)

## 1.2.0
- Neu: „Voll um“ und „Leer um“ als Zeitpunkt-Sensoren (wie „Nächster Wecker“): relative Anzeige in Home Assistant, nutzbar als Zeit-Auslöser in Automationen. Nur das Paar zur aktuellen Richtung ist gesetzt, das andere ist „unbekannt“

## 1.1.1
- MQTT: Ist der MQTT-Dienst beim Start nicht verfügbar, wird 2 Minuten lang erneut gefragt statt sofort auf die REST-API auszuweichen. Im REST-Betrieb wird alle 5 Minuten geprüft und automatisch zu MQTT gewechselt; per REST angelegte Zustände werden dabei entfernt (sonst erhielten die MQTT-Entitäten ein „_2“)
- Build: `build.yaml` entfernt (vom Supervisor als veraltet gemeldet), Multi-Arch-Basisimage `ghcr.io/home-assistant/base:3.24`
- `armv7` entfällt (von Home Assistant nicht mehr unterstützt, kein Basisimage mehr)
- Entwicklung: `-simulate` erzeugt Testwerte ohne Bluetooth

## 1.1.0
- Neu: Energiezähler „Energie geladen“ / „Energie entladen“ (kWh, für das Energie-Dashboard unter *Batteriespeicher*), Stand bleibt über Neustarts erhalten
- Neu: Restladezeit und Restlaufzeit (Minuten, aus geglättetem Strom; beim Pack in Reihe bis der vollste Akku voll bzw. der leerste leer ist)
- Neu: Live-Modus (`mode: live`) – Verbindung bleibt bestehen, Werte alle `live_interval` Sekunden (Standard 4 s)
- Neu: Diagnose-Sensor „Zyklen (unbestätigt)“, standardmäßig deaktiviert
- Sauberes Trennen beim Beenden auch mit mehreren gleichzeitigen Verbindungen

## 1.0.0
- Erste Version: Ladestand, Spannung, Strom, Leistung, Restkapazität, Energieinhalt, SOH, Zellspannungen, Zellendrift, Temperaturen und Fehlercode per MQTT-Discovery (Fallback REST-API)
- Mehrere Akkus, automatische Suche nach „ECO-WORTHY …“-Geräten
- Optionales Akkupack-Gerät für Reihen- oder Parallelschaltung
- Bluetooth über BlueZ des Hosts (D-Bus), Verbindung wird nach jeder Abfrage wieder getrennt
