// echo-solo macht den Echo ohne Home Assistant zum Sprachassistenten. Es läuft auf dem Echo selbst, neben hassmic
// (echo-dot-assist): hassmic hört das Weckwort, nimmt auf und spielt ab; echo-solo übernimmt die Rolle von Home
// Assistant und schickt Ton und Text zu OpenRouter. Ist Home Assistant verbunden, hält es sich heraus.

//go:debug x509usefallbackroots=1
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	forgetAfter = 5 * time.Minute  // so lange merkt es sich das Gespräch
	keepTurns   = 16               // höchstens so viele Nachrichten davon
	afterBoot   = 90 * time.Second // vorher übernimmt es nach dem Einschalten nicht
	giveWay     = 2 * time.Minute  // so lange lässt es Home Assistant danach den Vortritt
)

// so lange muss Home Assistant weg sein, bevor es übernimmt (die Tests warten kürzer)
var settle = 15 * time.Second

type app struct {
	ai      atomic.Pointer[client] // die Einstellungsseite tauscht ihn aus
	alone   atomic.Bool            // wir antworten, nicht Home Assistant
	replies *replies
	timers  *timers
	verbose bool // Fragen und Antworten mitschreiben

	mu      sync.Mutex
	conn    *echoConn
	pending []*timer // abgelaufen, während keine Verbindung da war

	history []message
	last    time.Time
}

func main() {
	cfgPath := flag.String("config", "/data/local/echo-solo/config", "Datei mit den Einstellungen")
	echo := flag.String("echo", "127.0.0.1:26053", "Anschluss des hassmic-Dienstes")
	keyPath := flag.String("key", "/data/local/hassmic/state/api_key", "Schlüssel dieses Anschlusses")
	listen := flag.String("antworten", "127.0.0.1:28791", "wo der Echo die Antworten abholt")
	check := flag.Bool("pruefen", false, "Schlüssel und Modelle einmal durchprobieren, ohne Echo")
	pageAddr := flag.String("seite", "", "wo die Einstellungsseite liegt, z. B. :28790 (leer: keine)")
	savedPath := flag.String("gespeichert", "", "Datei für das, was auf der Seite geändert wird")
	verbose := flag.Bool("v", false, "Fragen und Antworten ins Protokoll schreiben")
	flag.Parse()

	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		log.Fatal(err)
	}
	if *savedPath != "" {
		cfg = loadSaved(cfg, *savedPath)
	}
	ai := newClient(cfg)
	if *check {
		if err := selfTest(ai); err != nil {
			log.Fatal("Fehler: ", err)
		}
		return
	}
	l, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	a := newApp(ai, l.Addr().String(), *verbose)
	go func() { log.Fatal(http.Serve(l, a.replies)) }()
	if *pageAddr != "" && cfg.Password == "" {
		log.Print("keine Einstellungsseite: in den Einstellungen fehlt PASSWORT= (PASSWORT=ohne für eine Seite ohne Passwort)")
	} else if *pageAddr != "" && *savedPath != "" {
		s := &http.Server{Addr: *pageAddr, Handler: &page{a: a, saved: *savedPath}, ReadTimeout: 15 * time.Second,
			WriteTimeout: 90 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10}
		go func() { log.Print("Einstellungsseite: ", s.ListenAndServe()) }()
	}
	_, p, _ := net.SplitHostPort(*echo)
	port, _ := strconv.Atoi(p)
	linked := func() bool { return homeAssistantLinked("/proc/net/tcp", port) }

	// Nach dem Einschalten braucht das WLAN eine halbe Minute und Home Assistant danach noch etwas, bis es sich meldet.
	notBefore := time.Now().Add(afterBoot - uptime())
	for said := ""; ; time.Sleep(3 * time.Second) {
		gaveWay, err := a.session(*echo, *keyPath, linked, notBefore)
		if gaveWay {
			notBefore = time.Now().Add(giveWay)
		}
		if err != nil && err.Error() != said {
			said = err.Error()
			log.Print("Verbindung zum Echo: ", err)
		}
	}
}

func newApp(ai *client, addr string, verbose bool) *app {
	a := &app{replies: &replies{addr: addr}, verbose: verbose}
	a.ai.Store(ai)
	a.timers = &timers{notify: a.timerEvent}
	return a
}

func (a *app) timerEvent(event int, t *timer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.conn != nil && a.conn.send(msgVoiceTimer, timerMessage(event, t)) == nil {
		return
	}
	if event == timerFinished {
		a.pending = append(a.pending, t)
	}
}

func (a *app) setConn(c *echoConn) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.conn = c
	if c == nil {
		return
	}
	for _, t := range a.pending {
		c.send(msgVoiceTimer, timerMessage(timerFinished, t))
	}
	a.pending = nil
}

type packet struct {
	typ int
	p   []byte
}

// session hält eine Verbindung zu hassmic, bis sie abreißt. gaveWay: Home Assistant kam zurück und soll übernehmen.
func (a *app) session(addr, keyPath string, linked func() bool, notBefore time.Time) (gaveWay bool, err error) {
	key, err := readKey(keyPath)
	if err != nil {
		return false, err
	}
	c, err := dialEcho(addr, key)
	if err != nil {
		return false, err
	}
	defer c.c.Close()
	a.setConn(c)
	defer a.setConn(nil)
	defer a.alone.Store(false)
	log.Print("mit dem Echo verbunden")

	in, gone, quit := make(chan packet, 64), make(chan error, 1), make(chan struct{})
	defer close(quit)
	go func() {
		for {
			t, p, err := c.read()
			if err != nil {
				gone <- err
				return
			}
			select {
			case in <- packet{t, p}:
			case <-quit:
				return
			}
		}
	}()

	var r *run
	defer func() { r.stop() }()
	subscribed, lastLinked := false, time.Time{}
	if linked() {
		lastLinked = time.Now()
	}
	look, ping := time.NewTicker(time.Second), time.NewTicker(20*time.Second)
	defer look.Stop()
	defer ping.Stop()
	heard := time.Now()
	started := time.Now()
	for {
		select {
		case err := <-gone:
			return false, err
		case <-ping.C:
			if time.Since(heard) > 70*time.Second {
				return false, errors.New("der Echo antwortet nicht mehr")
			}
			if err := c.send(msgPing, nil); err != nil {
				return false, err
			}
		case <-look.C:
			now := time.Now()
			if linked() {
				lastLinked = now
			}
			switch {
			case subscribed && lastLinked.Equal(now):
				// hassmic nimmt nur einen Assistenten an und hat Home Assistant deshalb gerade abgewiesen; das fragt nicht
				// noch einmal. Nach einem Neustart von hassmic meldet es sich neu an, und wir warten so lange.
				log.Print("Home Assistant ist wieder da und übernimmt")
				c.subscribe(false)
				restartHassmic()
				return true, nil
			case !subscribed && now.After(notBefore) && now.Sub(lastLinked) > settle && now.Sub(started) > settle:
				if err := c.subscribe(true); err != nil {
					return false, err
				}
				subscribed = true
				a.alone.Store(true)
				log.Print("kein Home Assistant da: ich antworte jetzt selbst")
			}
		case m := <-in:
			heard = time.Now()
			switch m.typ {
			case msgPing:
				err = c.send(msgPong, nil)
			case msgDisconnect:
				c.send(msgDisconnectResp, nil)
				return false, errors.New("vom Echo getrennt")
			case msgVoiceRequest:
				f, perr := parse(m.p)
				if perr != nil {
					return false, perr
				}
				begin := false
				for _, x := range f {
					begin = begin || x.num == 1 && x.v != 0
				}
				r.stop()
				r = nil
				if begin {
					if err = c.send(msgVoiceResponse, nil); err == nil {
						r = a.start(c)
					}
				}
			case msgVoiceAudio:
				f, perr := parse(m.p)
				if perr != nil {
					return false, perr
				}
				for _, x := range f {
					if x.num == 1 && x.data != nil {
						r.audio(x.data)
					} else if x.num == 2 && x.v != 0 {
						r.endAudio()
					}
				}
			}
			if err != nil {
				return false, err
			}
		}
	}
}

// run ist eine Frage, vom Weckwort bis zur Antwort.
type run struct {
	cancel context.CancelFunc
	done   chan struct{}
	mu     sync.Mutex
	pcm    []byte
	end    endpointer
	ended  bool
	result chan verdict
}

func (r *run) audio(p []byte) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended {
		return
	}
	r.pcm = append(r.pcm, p...)
	if v := r.end.feed(p); v != goOn {
		r.ended = true
		r.result <- v
	}
}

// endAudio: der Echo hat das Ende der Frage selbst gehört.
func (r *run) endAudio() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.ended {
		r.ended = true
		r.result <- finished
	}
}

func (r *run) stop() {
	if r != nil {
		r.cancel()
		<-r.done
	}
}

func (a *app) start(c *echoConn) *run {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	r := &run{cancel: cancel, done: make(chan struct{}), result: make(chan verdict, 1)}
	go func() {
		defer close(r.done)
		defer cancel()
		c.event(evRunStart)
		c.event(evSTTStart)
		if code, err := a.handle(ctx, c, r); err != nil && ctx.Err() != context.Canceled {
			log.Print("Frage nicht beantwortet: ", err)
			c.event(evError, "code", code, "message", err.Error())
		}
		c.event(evRunEnd)
	}()
	return r
}

func (a *app) handle(ctx context.Context, c *echoConn, r *run) (string, error) {
	const silent = "stt-no-text-recognized"
	var v verdict
	select {
	case v = <-r.result:
	case <-ctx.Done():
		return "timeout", ctx.Err()
	}
	if v == nothing {
		return silent, errors.New("nichts gesagt")
	}
	c.event(evVADEnd)
	r.mu.Lock()
	pcm := r.pcm
	r.mu.Unlock()
	ai := a.ai.Load()
	t0 := time.Now()
	text, err := ai.transcribe(ctx, wav(pcm), "wav")
	if err != nil {
		return "stt-stream-failed", err
	}
	if text == "" {
		return silent, errors.New("nichts verstanden")
	}
	t1 := time.Now()
	c.event(evSTTEnd, "text", text)

	if time.Since(a.last) > forgetAfter {
		a.history = nil
	}
	answer, history, err := ai.answer(ctx, append(a.history[:len(a.history):len(a.history)], message{Role: "user", Content: text}), t1, a.timers.tool)
	if err != nil {
		return "intent-failed", err
	}
	a.history, a.last = shorten(history), time.Now()
	t2 := time.Now()
	more := "0"
	if strings.HasSuffix(answer, "?") {
		more = "1" // nach einer Rückfrage gleich weiter zuhören
	}
	c.event(evIntentEnd, "conversation_id", "solo", "continue_conversation", more)
	c.event(evTTSStart, "text", answer)

	// Die Sprache läuft noch, wenn diese Frage hier schon fertig ist: eigene Frist, nicht die der Frage.
	sctx, scancel := context.WithTimeout(context.Background(), 3*time.Minute)
	stop := context.AfterFunc(ctx, scancel)
	voice, err := ai.speak(sctx, answer)
	if !stop() || err != nil {
		scancel()
		if err == nil {
			voice.Close()
			err = ctx.Err()
		}
		return "tts-failed", err
	}
	c.event(evTTSEnd, "url", a.replies.put(closer{voice, scancel}))
	log.Printf("beantwortet: %d ms Hören, %d ms Denken, %d ms Stimme", t1.Sub(t0).Milliseconds(), t2.Sub(t1).Milliseconds(), time.Since(t2).Milliseconds())
	if a.verbose {
		log.Printf("Frage: %s | Antwort: %s", text, answer)
	}
	return "", nil
}

type closer struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c closer) Close() error {
	defer c.cancel()
	return c.ReadCloser.Close()
}

// shorten lässt alte Nachrichten weg, aber nur so, dass der Rest wieder mit einer Frage beginnt.
func shorten(h []message) []message {
	if len(h) <= keepTurns {
		return h
	}
	h = h[len(h)-keepTurns:]
	for i, m := range h {
		if m.Role == "user" {
			return h[i:]
		}
	}
	return nil
}

// probe ist das Ergebnis einer Runde: eine Frage sprechen lassen, sie erkennen, beantworten, die Antwort sprechen lassen.
type probe struct {
	Heard    string `json:"erkannt"`
	Answer   string `json:"antwort"`
	SpeakMs  int64  `json:"stimme_ms"`
	HearMs   int64  `json:"hoeren_ms"`
	ThinkMs  int64  `json:"denken_ms"`
	answered []byte
}

func roundTrip(ctx context.Context, ai *client) (*probe, error) {
	var p probe
	took := func(t0 time.Time) int64 { return time.Since(t0).Milliseconds() }
	t0 := time.Now()
	q, err := ai.say(ctx, "Wie viele Beine hat eine Spinne?")
	if err != nil {
		return nil, fmt.Errorf("Stimme: %w", err)
	}
	p.SpeakMs, t0 = took(t0), time.Now()
	if p.Heard, err = ai.transcribe(ctx, q, "mp3"); err != nil {
		return nil, fmt.Errorf("Spracherkennung: %w", err)
	}
	if p.Heard == "" {
		return nil, errors.New("die Spracherkennung hat nichts verstanden")
	}
	p.HearMs, t0 = took(t0), time.Now()
	ts := &timers{notify: func(int, *timer) {}}
	if p.Answer, _, err = ai.answer(ctx, []message{{Role: "user", Content: p.Heard}}, time.Now(), ts.tool); err != nil {
		return nil, fmt.Errorf("KI: %w", err)
	}
	p.ThinkMs = took(t0)
	ts.cancel("")
	if p.answered, err = ai.say(ctx, p.Answer); err != nil {
		return nil, fmt.Errorf("Stimme: %w", err)
	}
	return &p, nil
}

func selfTest(ai *client) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	p, err := roundTrip(ctx, ai)
	if err != nil {
		return err
	}
	fmt.Printf("Stimme:   ok (%d ms)\nErkannt:  %s (%d ms)\nAntwort:  %s (%d ms)\n", p.SpeakMs, p.Heard, p.HearMs, p.Answer, p.ThinkMs)
	if err := os.WriteFile("probe-antwort.mp3", p.answered, 0o644); err != nil {
		fmt.Printf("Alles in Ordnung (%d Bytes Sprache, nicht gespeichert).\n", len(p.answered))
		return nil
	}
	fmt.Println("Alles in Ordnung. Die gesprochene Antwort liegt in probe-antwort.mp3.")
	return nil
}
