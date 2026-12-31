package main

import (
	"encoding/binary"
	"math"
	"sort"
)

// Der Echo schickt 16 kHz, 16 Bit, mono. Das Ende einer Frage hört endpointer an der Pause danach.
const (
	sampleRate  = 16000
	frameBytes  = sampleRate / 50 * 2 // 20 ms
	frameMs     = 20
	minSpeechMs = 160  // so viel Sprache, bis es als Frage zählt
	pauseMs     = 900  // so lange Ruhe beendet die Frage
	noSpeechMs  = 6000 // so lange warten, bis jemand etwas sagt
	maxMs       = 20000
	marginDB    = 9.0
	quietestDB  = -52.0 // leiser ist nie Sprache
	loudFloorDB = -38.0 // höher wird das Grundrauschen nie angenommen
)

type verdict int

const (
	goOn     verdict = iota
	finished         // Frage zu Ende
	nothing          // niemand hat etwas gesagt
)

type endpointer struct {
	rest    []byte
	recent  []float64 // Pegel der letzten 3 s
	elapsed int
	speech  int
	quiet   int
	loudRun int
}

func levelDB(frame []byte) float64 {
	var sum float64
	n := len(frame) / 2
	for i := 0; i < n; i++ {
		s := float64(int16(binary.LittleEndian.Uint16(frame[2*i:]))) / 32768
		sum += s * s
	}
	return 10 * math.Log10(sum/float64(n)+1e-10)
}

func (e *endpointer) floor() float64 {
	s := append([]float64(nil), e.recent...)
	sort.Float64s(s)
	return math.Min(s[len(s)/10], loudFloorDB)
}

func (e *endpointer) feed(pcm []byte) verdict {
	e.rest = append(e.rest, pcm...)
	for len(e.rest) >= frameBytes {
		db := levelDB(e.rest[:frameBytes])
		e.rest = e.rest[frameBytes:]
		if e.recent = append(e.recent, db); len(e.recent) > 3000/frameMs {
			e.recent = e.recent[1:]
		}
		e.elapsed += frameMs
		if db > math.Max(e.floor()+marginDB, quietestDB) {
			// erst ab drei lauten Stücken am Stück: ein Klacken hält die Frage nicht offen
			if e.loudRun++; e.loudRun >= 3 {
				e.quiet = 0
			}
			e.speech += frameMs
		} else {
			e.loudRun = 0
			e.quiet += frameMs
		}
		switch {
		case e.speech >= minSpeechMs && e.quiet >= pauseMs, e.elapsed >= maxMs:
			if e.speech < minSpeechMs {
				return nothing
			}
			return finished
		case e.speech < minSpeechMs && e.elapsed >= noSpeechMs:
			return nothing
		}
	}
	return goOn
}

func wav(pcm []byte) []byte {
	h := make([]byte, 44, 44+len(pcm))
	copy(h, "RIFF")
	binary.LittleEndian.PutUint32(h[4:], uint32(36+len(pcm)))
	copy(h[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], 1)
	binary.LittleEndian.PutUint16(h[22:], 1)
	binary.LittleEndian.PutUint32(h[24:], sampleRate)
	binary.LittleEndian.PutUint32(h[28:], sampleRate*2)
	binary.LittleEndian.PutUint16(h[32:], 2)
	binary.LittleEndian.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	binary.LittleEndian.PutUint32(h[40:], uint32(len(pcm)))
	return append(h, pcm...)
}
