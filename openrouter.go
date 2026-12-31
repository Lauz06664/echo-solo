package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
)

type client struct {
	cfg  *Config
	base string
	http *http.Client

	mustThink atomic.Bool // dieses KI-Modell lehnt "nicht nachdenken" ab
}

func newClient(cfg *Config) *client {
	return &client{cfg: cfg, base: "https://openrouter.ai/api/v1", http: &http.Client{Transport: transport()}}
}

type apiError struct {
	path   string
	status int
	text   string
}

func (e *apiError) Error() string {
	switch e.status {
	case 401:
		return "OpenRouter nimmt den Schlüssel nicht an (401)"
	case 402:
		return "das Guthaben oder das Kostenlimit bei OpenRouter ist aufgebraucht (402)"
	case 429:
		return "OpenRouter hat gerade zu viele Anfragen, bitte gleich noch einmal versuchen (429)"
	}
	text := e.text
	var j struct{ Error struct{ Message string } }
	if json.Unmarshal([]byte(text), &j) == nil && j.Error.Message != "" {
		text = j.Error.Message
	}
	return fmt.Sprintf("%s: %s (%d)", e.path, text, e.status)
}

func (c *client) post(ctx context.Context, path string, in any) (*http.Response, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.Key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		t, _ := io.ReadAll(io.LimitReader(resp.Body, 600))
		return nil, &apiError{path, resp.StatusCode, strings.TrimSpace(string(t))}
	}
	return resp, nil
}

func (c *client) postJSON(ctx context.Context, path string, in, out any) error {
	resp, err := c.post(ctx, path, in)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

func (c *client) transcribe(ctx context.Context, audio []byte, format string) (string, error) {
	var out struct{ Text string }
	err := c.postJSON(ctx, "/audio/transcriptions", map[string]any{
		"model": c.cfg.STTModel, "language": c.cfg.Language,
		"input_audio": map[string]string{"data": base64.StdEncoding.EncodeToString(audio), "format": format},
	}, &out)
	return strings.TrimSpace(out.Text), err
}

func (c *client) speak(ctx context.Context, text string) (io.ReadCloser, error) {
	in := map[string]any{"model": c.cfg.TTSModel, "input": text, "response_format": "mp3"}
	if c.cfg.Voice != "" {
		in["voice"] = c.cfg.Voice
	}
	resp, err := c.post(ctx, "/audio/speech", in)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// say liefert die gesprochene Fassung am Stück.
func (c *client) say(ctx context.Context, text string) ([]byte, error) {
	b, err := c.speak(ctx, text)
	if err != nil {
		return nil, err
	}
	defer b.Close()
	p, err := io.ReadAll(io.LimitReader(b, 8<<20))
	if err == nil && len(p) == 0 {
		err = errors.New("es kam kein Ton")
	}
	return p, err
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

func fn(name, desc, params string) map[string]any {
	return map[string]any{"type": "function", "function": map[string]any{
		"name": name, "description": desc, "parameters": json.RawMessage(params)}}
}

var tools = []map[string]any{
	fn("timer_stellen", "Stellt einen Timer oder Wecker auf diesem Gerät. Es klingelt, wenn er abläuft.",
		`{"type":"object","properties":{"sekunden":{"type":"integer","description":"Dauer ab jetzt in Sekunden"},"name":{"type":"string","description":"Name, falls genannt, z. B. Nudeln"}},"required":["sekunden"]}`),
	fn("timer_abbrechen", "Bricht laufende Timer ab: den mit diesem Namen, ohne Namen alle.",
		`{"type":"object","properties":{"name":{"type":"string"}}}`),
	fn("timer_liste", "Nennt die laufenden Timer mit der restlichen Zeit.", `{"type":"object","properties":{}}`),
}

func (c *client) system(now time.Time) string {
	days := []string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"}
	t := now.In(c.cfg.Zone)
	s := "Du bist ein Sprachassistent in einem Lautsprecher. Deine Antwort wird vorgelesen: antworte auf Deutsch, " +
		"in ein bis drei kurzen Sätzen, außer es wird mehr verlangt, ohne Aufzählungen, Formatierung, Links oder Emojis. " +
		"Die Frage kommt aus einer Spracherkennung und kann Hörfehler enthalten. " +
		"Du hast kein Internet: bei Wetter, Nachrichten und anderem Aktuellem sag das, statt zu raten. " +
		"Geräte im Haus kannst du nicht steuern. Stelle nur eine Rückfrage, wenn es ohne sie nicht geht.\n" +
		"Jetzt ist " + days[t.Weekday()] + ", der " + t.Format("02.01.2006, 15:04") + " Uhr."
	if c.cfg.Place != "" {
		s += "\nDas Gerät steht in " + c.cfg.Place + "."
	}
	if c.cfg.Extra != "" {
		s += "\n" + c.cfg.Extra
	}
	return s
}

// answer fragt die KI. history sind die Nachrichten bisher, die letzte ist die neue Frage; zurück kommt sie ergänzt.
func (c *client) answer(ctx context.Context, history []message, now time.Time, run func(name, args string) string) (string, []message, error) {
	for range 4 {
		var out struct {
			Choices []struct {
				Message      message `json:"message"`
				FinishReason string  `json:"finish_reason"`
			}
		}
		in := map[string]any{
			"model": c.cfg.ChatModel, "max_tokens": 1500, "tools": tools,
			"messages": append([]message{{Role: "system", Content: c.system(now)}}, history...),
		}
		if !c.mustThink.Load() {
			in["reasoning"] = map[string]any{"effort": "none"} // schnell antworten statt lange nachdenken
		}
		err := c.postJSON(ctx, "/chat/completions", in, &out)
		var ae *apiError
		if errors.As(err, &ae) && ae.status == 400 && !c.mustThink.Swap(true) {
			delete(in, "reasoning") // manche Modelle lassen sich das Nachdenken nicht abschalten
			err = c.postJSON(ctx, "/chat/completions", in, &out)
		}
		if err != nil {
			return "", history, err
		}
		if len(out.Choices) == 0 {
			return "", history, fmt.Errorf("die KI hat nichts geantwortet")
		}
		m := out.Choices[0].Message
		m.Role = "assistant"
		history = append(history, m)
		if len(m.ToolCalls) == 0 {
			text := plain(m.Content)
			if text == "" {
				return "", history, fmt.Errorf("leere Antwort der KI (%s)", out.Choices[0].FinishReason)
			}
			return text, history, nil
		}
		for _, t := range m.ToolCalls {
			history = append(history, message{Role: "tool", ToolCallID: t.ID, Content: run(t.Function.Name, t.Function.Arguments)})
		}
	}
	return "", history, fmt.Errorf("die KI ist mit den Timern nicht fertig geworden")
}

var (
	mdMarks = regexp.MustCompile("[*_`#]+")
	spaces  = regexp.MustCompile(`\s+`)
)

// plain nimmt Formatierung heraus, die man sonst vorgelesen bekäme.
func plain(s string) string {
	return strings.TrimSpace(spaces.ReplaceAllString(mdMarks.ReplaceAllString(s, ""), " "))
}
