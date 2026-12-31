package main

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	mrand "math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flynn/noise"
)

// question schwillt an und ab wie ein gesprochener Satz: zwölf Silben in rund 3 s, danach etwas Stille.
func question() []byte {
	var out []byte
	for syllable := range 12 {
		length, gap, pitch := 170+syllable%3*30, 40+syllable%4*30, 110+float64(syllable%5)*12
		for i := range (length + gap) * sampleRate / 1000 {
			at, v := float64(i)/float64(length*sampleRate/1000), 0.0
			if at < 1 {
				for h := 1.0; h <= 8; h++ {
					v += math.Sin(2*math.Pi*pitch*h*float64(i)/sampleRate) / h
				}
				v *= 5000 * math.Sin(math.Pi*at)
			}
			n := int16(v)
			out = append(out, byte(n), byte(uint16(n)>>8))
		}
	}
	return append(out, make([]byte, sampleRate*2/5)...)
}

// room legt Rauschen mit dem Pegel db unter die Aufnahme und hängt Stille (nur Rauschen) an.
func room(speech []byte, tailMs int, db float64) []byte {
	out := make([]byte, len(speech)/2*2+tailMs*sampleRate/1000*2)
	rnd := mrand.New(mrand.NewSource(1))
	amp := 32768 * math.Pow(10, db/20)
	for i := 0; i+1 < len(out); i += 2 {
		v := rnd.NormFloat64() * amp
		if i+1 < len(speech) {
			v += float64(int16(uint16(speech[i]) | uint16(speech[i+1])<<8))
		}
		n := int16(max(-32768, min(32767, v)))
		out[i], out[i+1] = byte(n), byte(uint16(n)>>8)
	}
	return out
}

func TestEndOfQuestion(t *testing.T) {
	q := question()
	// die Aufnahme hat hinten selbst etwas Stille: Ende der Sprache suchen
	last := 0
	for i := 0; i+frameBytes <= len(q); i += frameBytes {
		if levelDB(q[i:i+frameBytes]) > -40 {
			last = i/32 + frameMs
		}
	}
	for _, noiseDB := range []float64{-75, -60, -50, -42} {
		var e endpointer
		in := room(q, 4000, noiseDB)
		at, v := 0, goOn
		for i := 0; i+1024 <= len(in) && v == goOn; i += 1024 {
			v, at = e.feed(in[i:i+1024]), (i+1024)/32
		}
		t.Logf("Rauschen %v dB: Sprache endet bei %d ms, erkannt bei %d ms", noiseDB, last, at)
		if v != finished || at < last+300 || at > last+1600 {
			t.Errorf("Rauschen %v dB: Ergebnis %v bei %d ms", noiseDB, v, at)
		}
	}
	for _, noiseDB := range []float64{-90, -60, -45} {
		var e endpointer
		if v := e.feed(room(nil, 7000, noiseDB)); v != nothing {
			t.Errorf("nur Rauschen %v dB: %v", noiseDB, v)
		}
	}
}

func TestHomeAssistantLinked(t *testing.T) {
	head := "  sl  local_address rem_address   st\n"
	for name, c := range map[string]struct {
		line string
		want bool
	}{
		"Home Assistant": {"   1: 3201A8C0:65C5 3C01A8C0:C001 01 0", true},
		"wir selbst":     {"   1: 0100007F:65C5 0100007F:C001 01 0", false},
		"wartet nur":     {"   1: 00000000:65C5 00000000:0000 0A 0", false},
		"anderer Port":   {"   1: 3201A8C0:7103 3C01A8C0:C001 01 0", false},
	} {
		p := filepath.Join(t.TempDir(), "tcp")
		os.WriteFile(p, []byte(head+c.line+"\n"), 0o600)
		if got := homeAssistantLinked(p, 26053); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestShortenStartsWithQuestion(t *testing.T) {
	var h []message
	for range 12 {
		h = append(h, message{Role: "user"}, message{Role: "assistant"}, message{Role: "tool"})
	}
	if s := shorten(h); len(s) == 0 || len(s) > keepTurns || s[0].Role != "user" {
		t.Fatalf("%d Nachrichten, zuerst %+v", len(s), s)
	}
}

// fakeEcho ist hassmics Seite der Verbindung, wie in proto_esphome.c.
type fakeEcho struct {
	*echoConn
	t *testing.T
}

func acceptEcho(t *testing.T, l net.Listener, key []byte) *fakeEcho {
	c, err := l.Accept()
	if err != nil {
		t.Error(err)
		return nil
	}
	e := &fakeEcho{&echoConn{c: c, r: bufio.NewReader(c)}, t}
	c.SetReadDeadline(time.Now().Add(20 * time.Second))
	if key != nil {
		hs, _ := noise.NewHandshakeState(noise.Config{
			CipherSuite: noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256),
			Random:      rand.Reader, Pattern: noise.HandshakeNN,
			Prologue: []byte("NoiseAPIInit\x00\x00"), PresharedKey: key, PresharedKeyPlacement: 0})
		e.readFrame()
		m1, err := e.readFrame()
		if err != nil || len(m1) < 1 || m1[0] != 0 {
			t.Error("Handschlag:", err)
			return nil
		}
		e.writeFrame([]byte("\x01echo\x00001122334455\x00"))
		if _, _, _, err := hs.ReadMessage(nil, m1[1:]); err != nil {
			t.Error("falscher Schlüssel:", err)
			return nil
		}
		m2, rx, tx, _ := hs.WriteMessage([]byte{0}, nil)
		e.writeFrame(m2)
		e.tx, e.rx = tx, rx
	}
	e.want(msgHello)
	e.send(msgHelloResp, nil)
	e.want(msgConnect)
	return e
}

func (e *fakeEcho) want(typ int) []pfield {
	e.t.Helper()
	for {
		t, p, err := e.read()
		if err != nil {
			e.t.Fatalf("warte auf Nachricht %d: %v", typ, err)
		}
		if t == typ {
			f, err := parse(p)
			if err != nil {
				e.t.Fatal(err)
			}
			return f
		}
	}
}

// wantEvent liest bis zu diesem Ereignis und gibt seine Werte zurück; ein Fehlerereignis bricht ab.
func (e *fakeEcho) wantEvent(typ int) map[string]string {
	e.t.Helper()
	for {
		got, kv := 0, map[string]string{}
		for _, f := range e.want(msgVoiceEvent) {
			if f.num == 1 {
				got = int(f.v)
			} else {
				d, _ := parse(f.data)
				v := ""
				if len(d) > 1 {
					v = string(d[1].data)
				}
				kv[string(d[0].data)] = v
			}
		}
		if got == typ {
			return kv
		}
		if got == evError {
			e.t.Fatalf("Fehler gemeldet: %v", kv)
		}
	}
}

func (e *fakeEcho) begin() {
	var b pbuf
	b.uint(1, 1)
	b.uint(3, 1)
	b.str(5, "alexa")
	e.send(msgVoiceRequest, b)
	e.want(msgVoiceResponse)
	e.wantEvent(evRunStart)
}

func (e *fakeEcho) say(pcm []byte) {
	for i := 0; i < len(pcm); i += 4096 {
		var b pbuf
		b.bytes(1, pcm[i:min(i+4096, len(pcm))])
		e.send(msgVoiceAudio, b)
	}
}

type fakeAPI struct {
	chats   atomic.Int32
	hang    atomic.Bool
	hanging chan struct{}
	last    atomic.Value // letzte Anfrage an die KI
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	var in map[string]any
	json.NewDecoder(q.Body).Decode(&in)
	if q.Header.Get("Authorization") != "Bearer test" {
		http.Error(w, "falscher Schlüssel", 401)
		return
	}
	switch q.URL.Path {
	case "/audio/transcriptions":
		b, _ := base64.StdEncoding.DecodeString(in["input_audio"].(map[string]any)["data"].(string))
		if in["input_audio"].(map[string]any)["format"] == "wav" && (string(b[:4]) != "RIFF" || len(b) < 100000) {
			http.Error(w, "keine Aufnahme", 400)
			return
		}
		fmt.Fprint(w, `{"text":" Stell einen Timer auf eine Sekunde. "}`)
	case "/chat/completions":
		f.last.Store(in)
		if f.hang.Load() {
			f.hanging <- struct{}{}
			<-q.Context().Done()
			return
		}
		if f.chats.Add(1) == 1 {
			fmt.Fprint(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"a","type":"function","function":{"name":"timer_stellen","arguments":"{\"sekunden\":1,\"name\":\"Ei\"}"}}]},"finish_reason":"tool_calls"}]}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"**Der Timer** läuft."},"finish_reason":"stop"}]}`)
	case "/audio/speech":
		if in["voice"] == "gibt-es-nicht" {
			http.Error(w, "unbekannte Stimme", 400)
			return
		}
		for i := range 5 {
			fmt.Fprintf(w, "MP3-Teil-%d;", i)
			w.(http.Flusher).Flush()
			time.Sleep(30 * time.Millisecond)
		}
	}
}

func setup(t *testing.T) (*app, *fakeAPI) {
	settle = 0
	api := &fakeAPI{hanging: make(chan struct{}, 1)}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	ai := newClient(&Config{Key: "test", ChatModel: "m", STTModel: "s", TTSModel: "t", Language: "de", Password: noPassword, Zone: time.UTC})
	ai.base = srv.URL
	a := newApp(ai, "", true)
	rs := httptest.NewServer(a.replies)
	t.Cleanup(rs.Close)
	a.replies.addr = strings.TrimPrefix(rs.URL, "http://")
	return a, api
}

func TestWholeQuestion(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	for name, k := range map[string][]byte{"mit Schlüssel": key, "ohne Schlüssel": nil} {
		t.Run(name, func(t *testing.T) {
			a, api := setup(t)
			keyFile := filepath.Join(t.TempDir(), "api_key")
			if k != nil {
				os.WriteFile(keyFile, []byte(base64.StdEncoding.EncodeToString(k)+"\n"), 0o600)
			}
			l, _ := net.Listen("tcp", "127.0.0.1:0")
			defer l.Close()
			over := make(chan struct{})
			go func() {
				defer close(over)
				a.session(l.Addr().String(), keyFile, func() bool { return false }, time.Time{})
			}()
			e := acceptEcho(t, l, k)
			if f := e.want(msgSubscribeVoice); len(f) != 2 || f[0].v != 1 || f[1].v != 4 {
				t.Fatalf("Anmeldung: %+v", f)
			}
			e.begin()
			e.say(room(question(), 2500, -60))
			e.wantEvent(evVADEnd)
			if got := e.wantEvent(evSTTEnd)["text"]; got != "Stell einen Timer auf eine Sekunde." {
				t.Errorf("erkannt: %q", got)
			}
			if f := e.want(msgVoiceTimer); string(f[0].data) != "solo-1" || string(f[1].data) != "Ei" {
				t.Errorf("Timer gestellt: %+v", f)
			}
			if got := e.wantEvent(evTTSStart)["text"]; got != "Der Timer läuft." {
				t.Errorf("Antwort: %q", got)
			}
			url := e.wantEvent(evTTSEnd)["url"]
			for range 2 { // hassmic holt sie bei einem Abriss ein zweites Mal
				resp, err := http.Get(url)
				if err != nil {
					t.Fatal(err)
				}
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if string(b) != "MP3-Teil-0;MP3-Teil-1;MP3-Teil-2;MP3-Teil-3;MP3-Teil-4;" {
					t.Errorf("Ton: %q", b)
				}
			}
			e.wantEvent(evRunEnd)
			if f := e.want(msgVoiceTimer); f[0].v != timerFinished {
				t.Errorf("Timer abgelaufen: %+v", f)
			}

			// zweite Frage: kennt die erste noch, wird mitten im Denken abgebrochen, die dritte geht wieder
			api.hang.Store(true)
			e.begin()
			e.say(room(question(), 2500, -60))
			<-api.hanging
			if n := len(api.last.Load().(map[string]any)["messages"].([]any)); n != 6 {
				t.Errorf("%d Nachrichten statt 6", n)
			}
			e.send(msgVoiceRequest, nil)
			e.wantEvent(evRunEnd)
			api.hang.Store(false)
			e.begin()
			e.say(room(question(), 2500, -60))
			e.wantEvent(evTTSEnd)
			e.c.Close()
			<-over
		})
	}
}

func TestSilence(t *testing.T) {
	a, _ := setup(t)
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	go a.session(l.Addr().String(), "gibt es nicht", func() bool { return false }, time.Time{})
	e := acceptEcho(t, l, nil)
	e.want(msgSubscribeVoice)
	e.begin()
	e.say(room(nil, 7000, -60))
	for {
		f := e.want(msgVoiceEvent)
		if f[0].num == 2 { // Ereignis 0 (Fehler) hat keine Nummer
			d, _ := parse(f[0].data)
			if string(d[1].data) != "stt-no-text-recognized" {
				t.Errorf("Fehler: %q", d[1].data)
			}
			break
		}
	}
	e.wantEvent(evRunEnd)
	e.c.Close()
}

func TestHomeAssistantFirst(t *testing.T) {
	a, _ := setup(t)
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	var ha atomic.Bool
	ha.Store(true)
	gave := make(chan bool, 1)
	go func() {
		g, _ := a.session(l.Addr().String(), "gibt es nicht", ha.Load, time.Time{})
		gave <- g
	}()
	e := acceptEcho(t, l, nil)
	e.c.SetReadDeadline(time.Now().Add(2500 * time.Millisecond))
	if _, _, err := e.read(); err == nil {
		t.Fatal("meldet sich an, obwohl Home Assistant da ist")
	}
	e.c.SetReadDeadline(time.Now().Add(10 * time.Second))
	ha.Store(false)
	if f := e.want(msgSubscribeVoice); len(f) != 2 {
		t.Fatalf("Anmeldung: %+v", f)
	}
	ha.Store(true)
	if f := e.want(msgSubscribeVoice); len(f) != 0 {
		t.Fatalf("Abmeldung: %+v", f)
	}
	if !<-gave {
		t.Error("hat Home Assistant nicht den Vortritt gelassen")
	}
}

// Ein Namensserver, der schweigt, darf den zweiten nicht verdecken.
func TestLookupSecondServer(t *testing.T) {
	const port = "28753"
	dead, err := net.ListenPacket("udp4", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	defer dead.Close()
	alive, err := net.ListenPacket("udp4", "127.0.0.2:"+port)
	if err != nil {
		t.Fatal(err)
	}
	defer alive.Close()
	go func() {
		b := make([]byte, 512)
		for {
			n, from, err := alive.ReadFrom(b)
			if err != nil {
				return
			}
			end := 12 // Frage: Name bis zur Null, dann Typ und Klasse
			for end < n && b[end] != 0 {
				end += int(b[end]) + 1
			}
			end += 5
			a := append([]byte{b[0], b[1], 0x81, 0x80, 0, 1, 0, 1, 0, 0, 0, 0}, b[12:end]...)
			a = append(a, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 10, 1, 2, 3)
			alive.WriteTo(a, from)
		}
	}()
	ip, err := lookup(t.Context(), "beispiel.example", []string{"127.0.0.1", "127.0.0.2"}, port)
	if err != nil || ip != "10.1.2.3" {
		t.Fatalf("%q, %v", ip, err)
	}
}
