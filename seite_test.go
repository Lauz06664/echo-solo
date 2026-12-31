package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func ask(p *page, method, path, body string, change func(h map[string]string)) *httptest.ResponseRecorder {
	h := map[string]string{"remote": "192.168.1.20:5000", "host": "192.168.1.50:28790",
		"origin": "http://192.168.1.50:28790", "type": "application/json"}
	if change != nil {
		change(h)
	}
	q := httptest.NewRequest(method, path, strings.NewReader(body))
	q.RemoteAddr, q.Host = h["remote"], h["host"]
	q.Header.Set("Origin", h["origin"])
	q.Header.Set("Content-Type", h["type"])
	if h["password"] != "" {
		q.SetBasicAuth("egal", h["password"])
	}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, q)
	return w
}

func TestPageWhoMayAsk(t *testing.T) {
	a, _ := setup(t)
	p := &page{a: a, saved: filepath.Join(t.TempDir(), "s")}
	set := func(k, v string) func(map[string]string) { return func(h map[string]string) { h[k] = v } }
	for name, c := range map[string]struct {
		method, path string
		change       func(map[string]string)
		want         int
	}{
		"eigenes Netz":           {"GET", "/", nil, 200},
		"aus dem Internet":       {"GET", "/", set("remote", "8.8.8.8:5000"), 403},
		"unter fremdem Namen":    {"GET", "/stand", set("host", "boese.example:28790"), 403},
		"fremde Seite schickt":   {"POST", "/speichern", set("origin", "http://boese.example"), 403},
		"ohne Herkunft":          {"POST", "/speichern", set("origin", ""), 403},
		"als Formular geschickt": {"POST", "/speichern", set("type", "text/plain"), 403},
		"gibt es nicht":          {"GET", "/config", nil, 404},
	} {
		if w := ask(p, c.method, c.path, "{}", c.change); w.Code != c.want {
			t.Errorf("%s: %d statt %d", name, w.Code, c.want)
		}
	}
	if w := ask(p, "GET", "/stand", "", nil); strings.Contains(w.Body.String(), a.ai.Load().cfg.Key) {
		t.Error("der Schlüssel ist zu sehen: ", w.Body.String())
	}
}

func TestPagePassword(t *testing.T) {
	wrongPassword = 0
	a, _ := setup(t)
	p := &page{a: a, saved: filepath.Join(t.TempDir(), "s")}
	for name, c := range map[string]struct {
		want, given string
		code        int
	}{
		"richtig":           {"geheim-ü", "geheim-ü", 200},
		"falsch":            {"geheim-ü", "geheim", 401},
		"keins angegeben":   {"geheim-ü", "", 401},
		"keins eingestellt": {"", "ohne", 401},
		"abgeschaltet":      {"ohne", "", 200},
	} {
		a.ai.Load().cfg.Password = c.want
		for _, path := range []string{"/", "/stand"} {
			w := ask(p, "GET", path, "", func(h map[string]string) { h["password"] = c.given })
			if w.Code != c.code || (c.code == 401) != (w.Header().Get("WWW-Authenticate") != "") {
				t.Errorf("%s, %s: %d", name, path, w.Code)
			}
		}
	}
	a.ai.Load().cfg.Password = "geheim"
	if w := ask(p, "POST", "/speichern", "{}", nil); w.Code != 401 {
		t.Errorf("speichern ohne Passwort: %d", w.Code)
	}
}

func TestPageSave(t *testing.T) {
	a, api := setup(t)
	api.chats.Store(1) // die Timer-Antwort überspringen
	p := &page{a: a, saved: filepath.Join(t.TempDir(), "s")}
	before := a.ai.Load()

	bad := `{"ki":"x/neu","hoeren":"x/hoert","stimmmodell":"x/spricht","stimme":"gibt-es-nicht"}`
	if w := ask(p, "POST", "/speichern", bad, nil); w.Code != 502 || !strings.Contains(w.Body.String(), "unbekannte Stimme") {
		t.Errorf("schlechte Stimme: %d %s", w.Code, w.Body)
	}
	if w := ask(p, "POST", "/speichern", `{"ki":"a b\nc","hoeren":"x/h","stimmmodell":"x/s"}`, nil); w.Code != 400 {
		t.Errorf("kein Modellname: %d", w.Code)
	}
	if _, err := os.Stat(p.saved); err == nil || a.ai.Load() != before {
		t.Fatal("trotz Fehler übernommen")
	}

	good := `{"ki":"x/neu","hoeren":"x/hoert","stimmmodell":"x/spricht","stimme":"Mia","ort":" Wien ","anweisung":"kurz\nund gut"}`
	if w := ask(p, "POST", "/speichern", good, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Der Timer läuft.") {
		t.Fatalf("speichern: %d %s", w.Code, w.Body)
	}
	c := loadSaved(before.cfg, p.saved) // wie nach einem Neustart
	if *c != *a.ai.Load().cfg || c.ChatModel != "x/neu" || c.Place != "Wien" || c.Key != "test" {
		t.Errorf("nach dem Neustart: %+v", *c)
	}
	b, _ := os.ReadFile(p.saved)
	if strings.Contains(string(b), `"test"`) {
		t.Error("der Schlüssel steht in der Datei der Seite")
	}
	os.WriteFile(p.saved, []byte("{kaputt"), 0o600)
	if loadSaved(before.cfg, p.saved) != before.cfg {
		t.Error("kaputte Datei nicht übergangen")
	}
	if w := ask(p, "POST", "/anhoeren", good, nil); w.Code != 200 || !strings.HasPrefix(w.Body.String(), "MP3-Teil-0") {
		t.Errorf("anhören: %d %s", w.Code, w.Body)
	}
}

func TestAPIErrorText(t *testing.T) {
	for want, e := range map[string]*apiError{
		"OpenRouter nimmt den Schlüssel nicht an (401)": {"/x", 401, "egal"},
		"/x: No such model (404)":                       {"/x", 404, `{"error":{"message":"No such model","code":404}}`},
		"/x: kaputt (500)":                              {"/x", 500, "kaputt"},
	} {
		if e.Error() != want {
			t.Errorf("%q statt %q", e.Error(), want)
		}
	}
}
