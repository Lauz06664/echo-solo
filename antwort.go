package main

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"sync"
)

// replies gibt dem Echo die gesprochene Antwort weiter, noch während sie ankommt. Es gibt immer nur die letzte.
type replies struct {
	addr string
	mu   sync.Mutex
	id   string
	cur  *reply
}

type reply struct {
	mu   sync.Mutex
	more *sync.Cond
	data []byte
	done bool
}

// put übernimmt eine Antwort und nennt die Adresse, unter der sie zu holen ist.
func (r *replies) put(src io.ReadCloser) string {
	p := &reply{}
	p.more = sync.NewCond(&p.mu)
	go func() {
		defer src.Close()
		buf := make([]byte, 8192)
		for {
			n, err := src.Read(buf)
			p.mu.Lock()
			p.data = append(p.data, buf[:n]...)
			p.done = err != nil || len(p.data) > 8<<20
			done := p.done
			p.more.Broadcast()
			p.mu.Unlock()
			if done {
				return
			}
		}
	}()
	var b [12]byte
	rand.Read(b[:])
	r.mu.Lock()
	defer r.mu.Unlock()
	r.id, r.cur = hex.EncodeToString(b[:]), p
	return "http://" + r.addr + "/" + r.id + ".mp3"
}

func (r *replies) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	r.mu.Lock()
	p, ok := r.cur, r.cur != nil && strings.TrimPrefix(q.URL.Path, "/") == r.id+".mp3"
	r.mu.Unlock()
	if !ok {
		http.NotFound(w, q)
		return
	}
	w.Header().Set("Content-Type", "audio/mpeg")
	for sent := 0; ; {
		p.mu.Lock()
		for len(p.data) == sent && !p.done {
			p.more.Wait()
		}
		part, done := p.data[sent:], p.done
		p.mu.Unlock()
		if len(part) > 0 {
			if _, err := w.Write(part); err != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			sent += len(part)
		} else if done {
			return
		}
	}
}
