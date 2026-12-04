# Changelog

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
