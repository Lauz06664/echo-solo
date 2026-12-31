# echo-solo

**Ein Echo Dot 2 als KI-Sprachassistent, ganz allein: ohne Home Assistant, ohne Server, ohne Raspberry Pi.**

[English](README.md)

echo-solo ist ein kleiner Zusatz zu [echo-dot-assist](https://github.com/Gamer92000/echo-dot-assist). Dieses Projekt befreit
den Echo von Amazon und verbindet ihn mit Home Assistant. echo-solo läuft daneben auf dem Echo und übernimmt die Rolle von
Home Assistant: Es schickt deine Frage zu [OpenRouter](https://openrouter.ai) und spielt die Antwort ab.

> [!CAUTION]
> **Auf eigene Gefahr.** Den Code hat eine KI (Claude) zusammen mit dem Autor geschrieben. Er wurde nicht unabhängig geprüft
> und nur auf **einem** Echo Dot 2 ausprobiert. Für echo-dot-assist muss der Echo entsperrt und gerootet sein, und dabei kann
> er für immer kaputtgehen.

## Was es kann

- Fragen und Nachfragen beantworten (es merkt sich das Gespräch 5 Minuten)
- Timer bis 24 Stunden per Sprache
- Uhrzeit und Datum nennen
- die drei Modelle und die Stimme **im Browser** auswählen und anhören
- von selbst Platz machen, solange Home Assistant verbunden ist

Es sucht **nicht** im Internet (kein Wetter, keine Nachrichten), steuert keine Geräte und spielt keine Musik auf Zuruf.

<img src="bilder/einstellungsseite.jpg" alt="Die Einstellungsseite am Handy: je eine Karte für Zuhören, Antworten und Sprechen mit einer Auswahlliste der Modelle, darunter Speichern" width="280">

## Was du brauchst

- einen **Echo Dot 2. Generation** (RS03QR, „biscuit“), auf dem
  [echo-dot-assist](https://github.com/Gamer92000/echo-dot-assist) schon läuft
- einen Windows-PC, ein Micro-USB-**Datenkabel** und adb (`winget install Google.PlatformTools`)
- einen API-Schlüssel von [OpenRouter](https://openrouter.ai). **Setz ein Kostenlimit**, denn er liegt danach auf dem Echo

## Installieren

1. **Schalte die Uhr des Echo ein.** Auf der Seite von echo-dot-assist, `http://ADRESSE-DES-ECHO:28931`, unter
   **System › Time › Time from the internet**. Das ist anfangs aus. Der Echo hat keine Batterie für seine Uhr, und ohne
   richtige Uhrzeit klappt keine sichere Verbindung.
2. Lade das ZIP unter **Releases** herunter und entpacke es. (Oder bau es selbst: [Go](https://go.dev/dl) installieren und
   `bauen.ps1` starten.)
3. Steck den Echo am PC an und starte im entpackten Ordner:

   ```powershell
   powershell -ExecutionPolicy Bypass -File .\installieren.ps1
   ```

   Es fragt nach dem Schlüssel und einem Passwort für die Einstellungsseite und probiert Schlüssel und Modelle zuerst am PC
   aus. Erst dann ändert es etwas am Echo.
4. Ist der Echo in Home Assistant, deaktiviere ihn dort. Etwa 90 Sekunden nach dem Einschalten antwortet echo-solo.

Modelle und Stimme änderst du unter `http://ADRESSE-DES-ECHO:28790`. Als Benutzername geht irgendetwas. Beim Speichern wird
zuerst eine echte Frage ausprobiert. Klappt sie nicht, bleibt die alte Einstellung.

**Entfernen** kannst du alles mit `entfernen.ps1`. Das löscht auch den Schlüssel vom Echo.

## Kosten

Alles läuft über deinen OpenRouter-Schlüssel. Mit den voreingestellten Modellen kostet eine kurze Frage ungefähr ein Drittel
US-Cent (geschätzt nach den Listenpreisen vom Dezember 2026). Das meiste davon ist die Stimme, lange Antworten kosten also
mehr. Auch **Stimme anhören** und **Speichern** schicken echte Anfragen.

## Datenschutz und Sicherheit

- **Nach dem Weckwort geht die Aufnahme deiner Frage zu OpenRouter** und von dort zu den Firmen, deren Modelle du ausgewählt
  hast. Vor dem Weckwort wird nichts verschickt.
- Der Schlüssel liegt auf dem Echo in einer Datei, die nur echo-solo und root lesen können. Die Seite zeigt ihn nie an.
- Die Einstellungsseite antwortet nur Geräten aus deinem Netz und weist Anfragen fremder Webseiten ab. Sie läuft ohne
  Verschlüsselung, auch das Passwort geht also unverschlüsselt durch dein Netz. Nimm eines, das du sonst nirgends verwendest,
  und gib die Seite nie ins Internet frei.
- Fragen und Antworten werden nicht mitgeschrieben, außer du startest es mit `-v`.
- Hat Home Assistant dem Echo nie einen Schlüssel gegeben, nimmt echo-dot-assist auf Port 26053 unverschlüsselte Verbindungen
  aus deinem Netz an. Das macht echo-dot-assist so, echo-solo ändert daran nichts.

## Was getestet ist und was nicht

| | |
|---|---|
| Gesprochene Fragen, Start ohne Home Assistant | auf einem Echo Dot 2 ausprobiert |
| Übergabe an Home Assistant, wenn es zurückkommt | im Protokoll gesehen, aber nicht geprüft, ob Home Assistant danach antwortet. Falls nicht: Echo neu starten |
| Nachfragen | automatische Tests mit einem nachgebauten Echo |
| Einstellungsseite: auswählen, anhören, speichern | auf demselben Echo ausprobiert |
| **Passwort** der Einstellungsseite | nur automatische Tests, noch nicht auf einem Echo |
| Timer per Sprache | automatische Tests mit einem nachgebauten Echo |
| Ein Echo, der **nie** in Home Assistant war | müsste laut Quelltext von echo-dot-assist gehen, nicht ausprobiert |
| Handy-Hotspot und Powerbank | nicht ausprobiert |
| Andere Echo-Modelle | nicht unterstützt, die Installation bricht ab |

## Technik, ähnliche Projekte, Dank

Mehr dazu steht in der [englischen Anleitung](README.md#how-it-works).

Ohne [echo-dot-assist](https://github.com/Gamer92000/echo-dot-assist) und die Arbeit von
[R0rt1z2](https://github.com/R0rt1z2) am Entsperren gäbe es das alles nicht.

Lizenz: [MIT](LICENSE), verwendete Bibliotheken: [THIRD-PARTY.txt](THIRD-PARTY.txt). Kein Zusammenhang mit Amazon, OpenRouter,
Home Assistant oder echo-dot-assist. Echo und Alexa sind Marken von Amazon.
