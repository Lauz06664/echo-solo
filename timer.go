package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	timerStarted   = 0
	timerCancelled = 2
	timerFinished  = 3
)

type timer struct {
	id, name string
	total    int
	end      time.Time
	t        *time.Timer
}

// timers sind die laufenden Timer. notify sagt dem Echo Bescheid; er klingelt dann selbst.
type timers struct {
	mu     sync.Mutex
	next   int
	run    map[string]*timer
	notify func(event int, t *timer)
}

func (ts *timers) tool(name, args string) string {
	var in struct {
		Sekunden int    `json:"sekunden"`
		Name     string `json:"name"`
	}
	if args != "" {
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return "Fehler: ungültige Angaben"
		}
	}
	switch name {
	case "timer_stellen":
		if in.Sekunden < 1 || in.Sekunden > 24*3600 {
			return "Fehler: ein Timer geht von 1 Sekunde bis 24 Stunden"
		}
		ts.start(in.Sekunden, in.Name)
		return "gestellt"
	case "timer_abbrechen":
		return fmt.Sprintf("%d abgebrochen", ts.cancel(in.Name))
	case "timer_liste":
		return ts.list()
	}
	return "Fehler: unbekannte Funktion"
}

func (ts *timers) start(seconds int, name string) {
	ts.mu.Lock()
	ts.next++
	t := &timer{id: "solo-" + strconv.Itoa(ts.next), name: name, total: seconds, end: time.Now().Add(time.Duration(seconds) * time.Second)}
	if ts.run == nil {
		ts.run = map[string]*timer{}
	}
	ts.run[t.id] = t
	t.t = time.AfterFunc(time.Duration(seconds)*time.Second, func() {
		ts.mu.Lock()
		_, ok := ts.run[t.id]
		delete(ts.run, t.id)
		ts.mu.Unlock()
		if ok {
			ts.notify(timerFinished, t)
		}
	})
	ts.mu.Unlock()
	ts.notify(timerStarted, t)
}

func (ts *timers) cancel(name string) int {
	ts.mu.Lock()
	var gone []*timer
	for id, t := range ts.run {
		if name == "" || strings.EqualFold(name, t.name) {
			t.t.Stop()
			delete(ts.run, id)
			gone = append(gone, t)
		}
	}
	ts.mu.Unlock()
	for _, t := range gone {
		ts.notify(timerCancelled, t)
	}
	return len(gone)
}

func (ts *timers) list() string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if len(ts.run) == 0 {
		return "kein Timer läuft"
	}
	var out []string
	for _, t := range ts.run {
		n := t.name
		if n == "" {
			n = "ohne Namen"
		}
		out = append(out, fmt.Sprintf("%s: noch %d Sekunden von %d", n, int(time.Until(t.end).Seconds()), t.total))
	}
	sort.Strings(out)
	return strings.Join(out, "; ")
}

func timerMessage(event int, t *timer) []byte {
	var b pbuf
	b.uint(1, uint64(event))
	b.str(2, t.id)
	b.str(3, t.name)
	b.uint(4, uint64(t.total))
	if event == timerStarted {
		b.uint(5, uint64(t.total))
		b.uint(6, 1)
	}
	return b
}
