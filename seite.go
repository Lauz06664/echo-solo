package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const noPassword = "ohne"

//go:embed seite.html
var pageHTML []byte

// page ist die Einstellungsseite. Das Passwort lässt sich abschalten (PASSWORT=ohne), darum gilt in jedem Fall: nur aus
// dem eigenen Netz, keine Anfragen, die eine fremde Internetseite über den Browser schickt, und der OpenRouter-Schlüssel
// ist weder zu sehen noch zu ändern.
type page struct {
	a     *app
	saved string // Datei mit dem, was hier geändert wurde

	busy sync.Mutex // nur eine Probe auf einmal
	slow sync.Mutex // falsche Passwörter der Reihe nach, jedes mit Wartezeit
	mu   sync.Mutex
	cat  *catalog
	at   time.Time
}

// settings sind die Einstellungen, die man auf der Seite ändern kann.
type settings struct {
	Chat  string `json:"ki"`
	STT   string `json:"hoeren"`
	TTS   string `json:"stimmmodell"`
	Voice string `json:"stimme"`
	Place string `json:"ort"`
	Extra string `json:"anweisung"`
}

func (c *Config) settings() settings {
	return settings{c.ChatModel, c.STTModel, c.TTSModel, c.Voice, c.Place, c.Extra}
}

func (c Config) with(s settings) *Config {
	c.ChatModel, c.STTModel, c.TTSModel, c.Voice, c.Place, c.Extra = s.Chat, s.STT, s.TTS, s.Voice, s.Place, s.Extra
	return &c
}

var modelID = regexp.MustCompile(`^[A-Za-z0-9~][A-Za-z0-9._:/~-]{2,99}$`)

func (s settings) valid() error {
	for _, m := range []string{s.Chat, s.STT, s.TTS} {
		if !modelID.MatchString(m) {
			return fmt.Errorf("%q ist kein Modellname", m)
		}
	}
	if len(s.Voice) > 120 || len(s.Place) > 200 || len(s.Extra) > 2000 {
		return errors.New("eine Angabe ist zu lang")
	}
	return nil
}

// loadSaved ergänzt die Einstellungen aus der Datei "config" um das, was auf der Seite geändert wurde.
func loadSaved(cfg *Config, path string) *Config {
	b, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	s := cfg.settings()
	if err := json.Unmarshal(b, &s); err != nil || s.valid() != nil {
		log.Print("die auf der Seite gespeicherten Einstellungen sind unbrauchbar, es gelten die aus config")
		return cfg
	}
	return cfg.with(s)
}

func save(path string, s settings) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.Create(path + ".neu")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync() // der Echo wird oft einfach ausgesteckt
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(path+".neu", path)
}

// --- was OpenRouter anbietet

type model struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Price  string   `json:"preis,omitempty"`
	Voices []string `json:"stimmen,omitempty"`
}

type catalog struct {
	Chat []model `json:"ki"`
	STT  []model `json:"hoeren"`
	TTS  []model `json:"stimmmodell"`
}

func (c *client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", c.base+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s: HTTP %d", path, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
}

func perMillion(s string) (float64, bool) {
	var f float64
	if _, err := fmt.Sscan(s, &f); err != nil || f < 0 {
		return 0, false
	}
	return f * 1e6, true
}

func (c *client) catalog(ctx context.Context) (*catalog, error) {
	var cat catalog
	var chat struct {
		Data []struct {
			ID, Name     string
			Params       []string `json:"supported_parameters"`
			Architecture struct {
				Out []string `json:"output_modalities"`
			}
			Pricing struct{ Prompt, Completion string }
		}
	}
	if err := c.get(ctx, "/models", &chat); err != nil {
		return nil, err
	}
	for _, m := range chat.Data {
		// ohne Funktionsaufrufe gäbe es keine Timer; ":batch" antwortet erst nach Stunden
		if !slices.Contains(m.Params, "tools") || !slices.Equal(m.Architecture.Out, []string{"text"}) || strings.HasSuffix(m.ID, ":batch") {
			continue
		}
		x := model{ID: m.ID, Name: m.Name}
		in, ok1 := perMillion(m.Pricing.Prompt)
		out, ok2 := perMillion(m.Pricing.Completion)
		if ok1 && ok2 {
			x.Price = fmt.Sprintf("%.2f $ / %.2f $", in, out)
		}
		cat.Chat = append(cat.Chat, x)
	}
	var audio struct {
		Data []struct {
			ID, Name string
			Out      []struct {
				Params struct {
					Voice  struct{ Values []string }
					Format struct{ Values []string } `json:"response_format"`
				} `json:"supported_parameters"`
			} `json:"output_modalities"`
		}
	}
	if err := c.get(ctx, "/audio/transcriptions/models", &audio); err != nil {
		return nil, err
	}
	for _, m := range audio.Data {
		if !strings.HasSuffix(m.ID, ":batch") {
			cat.STT = append(cat.STT, model{ID: m.ID, Name: m.Name})
		}
	}
	audio.Data = nil
	if err := c.get(ctx, "/audio/speech/models", &audio); err != nil {
		return nil, err
	}
	for _, m := range audio.Data {
		if len(m.Out) > 0 && slices.Contains(m.Out[0].Params.Format.Values, "mp3") {
			cat.TTS = append(cat.TTS, model{ID: m.ID, Name: m.Name, Voices: m.Out[0].Params.Voice.Values})
		}
	}
	for _, l := range [][]model{cat.Chat, cat.STT, cat.TTS} {
		slices.SortFunc(l, func(a, b model) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	}
	return &cat, nil
}

func (p *page) models(ctx context.Context) (*catalog, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cat != nil && time.Since(p.at) < time.Hour {
		return p.cat, nil
	}
	c, err := p.a.ai.Load().catalog(ctx)
	if err != nil {
		return nil, err
	}
	p.cat, p.at = c, time.Now()
	return c, nil
}

// --- die Seite

func sendJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func failed(w http.ResponseWriter, code int, err error) {
	sendJSON(w, code, map[string]string{"fehler": err.Error()})
}

// allowed: nur Geräte aus dem eigenen Netz, nur unter der IP-Adresse aufgerufen (sonst könnte eine fremde Seite ihren
// Namen auf den Echo zeigen lassen), und Änderungen nur von der Seite selbst.
func allowed(q *http.Request) bool {
	h, _, err := net.SplitHostPort(q.RemoteAddr)
	if err != nil {
		return false
	}
	if ip := net.ParseIP(h); ip == nil || !(ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) {
		return false
	}
	host := q.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if net.ParseIP(host) == nil && host != "localhost" {
		return false
	}
	if q.Method == "GET" {
		return true
	}
	o, err := url.Parse(q.Header.Get("Origin"))
	return err == nil && o.Host == q.Host && strings.HasPrefix(q.Header.Get("Content-Type"), "application/json")
}

// wrongPassword bremst das Durchprobieren von Passwörtern (die Tests warten kürzer)
var wrongPassword = time.Second

// knows prüft das Passwort. Der Name dazu ist egal.
func (p *page) knows(q *http.Request) bool {
	want := p.a.ai.Load().cfg.Password
	if want == noPassword {
		return true
	}
	_, got, ok := q.BasicAuth()
	if !ok || want == "" {
		return false
	}
	a, b := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	if subtle.ConstantTimeCompare(a[:], b[:]) == 1 {
		return true
	}
	p.slow.Lock()
	defer p.slow.Unlock()
	time.Sleep(wrongPassword)
	return false
}

func (p *page) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; media-src blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if !allowed(q) {
		http.Error(w, "nicht erlaubt", http.StatusForbidden)
		return
	}
	if !p.knows(q) {
		h.Set("WWW-Authenticate", `Basic realm="echo-solo", charset="UTF-8"`)
		http.Error(w, "Passwort nötig", http.StatusUnauthorized)
		return
	}
	switch q.Method + " " + q.URL.Path {
	case "GET /":
		h.Set("Content-Type", "text/html; charset=utf-8")
		w.Write(pageHTML)
	case "GET /stand":
		sendJSON(w, 200, map[string]any{"einstellungen": p.a.ai.Load().cfg.settings(), "allein": p.a.alone.Load()})
	case "GET /modelle":
		ctx, cancel := context.WithTimeout(q.Context(), 30*time.Second)
		defer cancel()
		c, err := p.models(ctx)
		if err != nil {
			failed(w, 502, fmt.Errorf("OpenRouter nicht erreicht: %w", err))
			return
		}
		sendJSON(w, 200, c)
	case "POST /anhoeren", "POST /speichern":
		p.change(w, q, q.URL.Path == "/speichern")
	default:
		http.NotFound(w, q)
	}
}

func (p *page) change(w http.ResponseWriter, q *http.Request, keep bool) {
	var s settings
	if err := json.NewDecoder(http.MaxBytesReader(w, q.Body, 16<<10)).Decode(&s); err != nil {
		failed(w, 400, errors.New("unverständliche Angaben"))
		return
	}
	for _, v := range []*string{&s.Chat, &s.STT, &s.TTS, &s.Voice, &s.Place, &s.Extra} {
		*v = strings.TrimSpace(*v)
	}
	if err := s.valid(); err != nil {
		failed(w, 400, err)
		return
	}
	if !p.busy.TryLock() {
		failed(w, 429, errors.New("es läuft gerade schon eine Probe"))
		return
	}
	defer p.busy.Unlock()
	ctx, cancel := context.WithTimeout(q.Context(), 60*time.Second)
	defer cancel()
	old := p.a.ai.Load()
	ai := &client{cfg: old.cfg.with(s), base: old.base, http: old.http}
	if !keep {
		b, err := ai.say(ctx, "Hallo! So klinge ich, wenn ich dir antworte.")
		if err != nil {
			failed(w, 502, fmt.Errorf("Stimme: %w", err))
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write(b)
		return
	}
	res, err := roundTrip(ctx, ai)
	if err != nil {
		failed(w, 502, err)
		return
	}
	if err := save(p.saved, s); err != nil {
		failed(w, 500, fmt.Errorf("nicht gespeichert: %w", err))
		return
	}
	p.a.ai.Store(ai)
	log.Print("neue Einstellungen von der Seite übernommen")
	sendJSON(w, 200, res)
}
