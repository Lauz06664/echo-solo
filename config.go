package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"
	_ "time/tzdata" // der Echo hat keine Zeitzonendaten, die Go lesen kann
)

// Config sind die Einstellungen aus der Datei "config" (eine Zeile je Einstellung: NAME=Wert).
type Config struct {
	Key       string // OpenRouter-Schlüssel
	ChatModel string
	STTModel  string
	TTSModel  string
	Voice     string
	Language  string
	Place     string
	Extra     string // eigene Anweisung an die KI
	Password  string // für die Einstellungsseite; "ohne": keins
	Zone      *time.Location
}

func loadConfig(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	v := map[string]string{
		"KI_MODELL":    "anthropic/claude-haiku-5.5",
		"HOER_MODELL":  "mistralai/voxtral-mini-transcribe-3-1",
		"STIMM_MODELL": "microsoft/mai-voice-2.1-flash",
		"STIMME":       "de-DE-Mia:MAI-Voice-2.1-Flash",
		"SPRACHE":      "de",
		"ZEITZONE":     "Europe/Berlin",
	}
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(s.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if val = strings.TrimSpace(val); val != "" {
			v[strings.TrimSpace(name)] = val
		}
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	if v["SCHLUESSEL"] == "" {
		return nil, fmt.Errorf("in %s fehlt SCHLUESSEL=", path)
	}
	zone, err := time.LoadLocation(v["ZEITZONE"])
	if err != nil {
		return nil, fmt.Errorf("ZEITZONE: %w", err)
	}
	return &Config{
		Key: v["SCHLUESSEL"], ChatModel: v["KI_MODELL"], STTModel: v["HOER_MODELL"], TTSModel: v["STIMM_MODELL"],
		Voice: v["STIMME"], Language: v["SPRACHE"], Place: v["ORT"], Extra: v["ANWEISUNG"],
		Password: v["PASSWORT"], Zone: zone,
	}, nil
}
