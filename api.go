package main

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/flynn/noise"
)

// Nachrichten der ESPHome-Schnittstelle, soweit wir sie brauchen (Nummern aus api.proto).
const (
	msgHello          = 1
	msgHelloResp      = 2
	msgConnect        = 3
	msgDisconnect     = 5
	msgDisconnectResp = 6
	msgPing           = 7
	msgPong           = 8
	msgSubscribeVoice = 89
	msgVoiceRequest   = 90
	msgVoiceResponse  = 91
	msgVoiceEvent     = 92
	msgVoiceAudio     = 106
	msgVoiceTimer     = 115
)

const (
	evError     = 0
	evRunStart  = 1
	evRunEnd    = 2
	evSTTStart  = 3
	evSTTEnd    = 4
	evIntentEnd = 6
	evTTSStart  = 7
	evTTSEnd    = 8
	evVADEnd    = 12
)

// --- Protobuf, nur das Nötigste

type pbuf []byte

func (b *pbuf) uint(field int, v uint64) {
	if v != 0 {
		*b = binary.AppendUvarint(*b, uint64(field)<<3)
		*b = binary.AppendUvarint(*b, v)
	}
}

func (b *pbuf) bytes(field int, v []byte) {
	*b = binary.AppendUvarint(*b, uint64(field)<<3|2)
	*b = binary.AppendUvarint(*b, uint64(len(v)))
	*b = append(*b, v...)
}

func (b *pbuf) str(field int, v string) {
	if v != "" {
		b.bytes(field, []byte(v))
	}
}

type pfield struct {
	num  int
	v    uint64
	data []byte
}

func parse(p []byte) ([]pfield, error) {
	var out []pfield
	bad := errors.New("unverständliche Nachricht")
	for len(p) > 0 {
		key, n := binary.Uvarint(p)
		if n <= 0 {
			return nil, bad
		}
		p = p[n:]
		f := pfield{num: int(key >> 3)}
		switch key & 7 {
		case 0:
			if f.v, n = binary.Uvarint(p); n <= 0 {
				return nil, bad
			}
			p = p[n:]
		case 1, 5:
			n = 8
			if key&7 == 5 {
				n = 4
			}
			if len(p) < n {
				return nil, bad
			}
			p = p[n:]
		case 2:
			l, n := binary.Uvarint(p)
			if n <= 0 || l > uint64(len(p)-n) {
				return nil, bad
			}
			f.data = p[n : n+int(l)]
			p = p[n+int(l):]
		default:
			return nil, bad
		}
		out = append(out, f)
	}
	return out, nil
}

// --- Verbindung zum hassmic-Dienst auf demselben Gerät

type echoConn struct {
	c      net.Conn
	r      *bufio.Reader
	mu     sync.Mutex // schützt das Senden
	tx, rx *noise.CipherState
}

// readKey liest den Schlüssel, den Home Assistant dem Echo gegeben hat. Keine Datei: noch keiner gesetzt.
func readKey(path string) ([]byte, error) {
	t, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(t)))
	if err != nil || len(k) != 32 {
		return nil, fmt.Errorf("%s enthält keinen gültigen Schlüssel", path)
	}
	return k, nil
}

func dialEcho(addr string, key []byte) (*echoConn, error) {
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	e := &echoConn{c: c, r: bufio.NewReader(c)}
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if key != nil {
		err = e.handshake(key)
	}
	if err == nil {
		var b pbuf
		b.str(1, "echo-solo")
		b.uint(2, 1)
		b.uint(3, 14)
		err = e.send(msgHello, b)
	}
	if err == nil {
		var t int
		if t, _, err = e.read(); err == nil && t != msgHelloResp {
			err = fmt.Errorf("unerwartete Antwort %d statt der Begrüßung", t)
		}
	}
	if err == nil {
		err = e.send(msgConnect, nil)
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	c.SetDeadline(time.Time{})
	return e, nil
}

func (e *echoConn) writeFrame(p []byte) error {
	b := append([]byte{1, byte(len(p) >> 8), byte(len(p))}, p...)
	_, err := e.c.Write(b)
	return err
}

func (e *echoConn) readFrame() ([]byte, error) {
	var h [3]byte
	if _, err := io.ReadFull(e.r, h[:]); err != nil {
		return nil, err
	}
	if h[0] != 1 {
		return nil, errors.New("die Gegenstelle verschlüsselt nicht")
	}
	p := make([]byte, int(h[1])<<8|int(h[2]))
	_, err := io.ReadFull(e.r, p)
	return p, err
}

func (e *echoConn) handshake(key []byte) error {
	hs, err := noise.NewHandshakeState(noise.Config{
		CipherSuite: noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256),
		Random:      rand.Reader, Pattern: noise.HandshakeNN, Initiator: true,
		Prologue: []byte("NoiseAPIInit\x00\x00"), PresharedKey: key, PresharedKeyPlacement: 0,
	})
	if err != nil {
		return err
	}
	m1, _, _, err := hs.WriteMessage([]byte{0}, nil)
	if err != nil {
		return err
	}
	if err := e.writeFrame(nil); err != nil {
		return err
	}
	if err := e.writeFrame(m1); err != nil {
		return err
	}
	if _, err := e.readFrame(); err != nil { // Name des Geräts
		return err
	}
	m2, err := e.readFrame()
	if err != nil {
		return err
	}
	if len(m2) < 1 || m2[0] != 0 {
		return errors.New("der Echo lehnt den Schlüssel ab")
	}
	_, e.tx, e.rx, err = hs.ReadMessage(nil, m2[1:])
	return err
}

func (e *echoConn) send(typ int, p []byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if e.tx == nil {
		b := []byte{0}
		b = binary.AppendUvarint(b, uint64(len(p)))
		b = binary.AppendUvarint(b, uint64(typ))
		_, err := e.c.Write(append(b, p...))
		return err
	}
	in := append([]byte{byte(typ >> 8), byte(typ), byte(len(p) >> 8), byte(len(p))}, p...)
	out, err := e.tx.Encrypt(nil, nil, in)
	if err != nil {
		return err
	}
	return e.writeFrame(out)
}

func (e *echoConn) read() (int, []byte, error) {
	if e.rx == nil {
		pre, err := e.r.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		if pre != 0 {
			return 0, nil, errors.New("der Echo verlangt einen Schlüssel")
		}
		l, err := binary.ReadUvarint(e.r)
		if err != nil {
			return 0, nil, err
		}
		t, err := binary.ReadUvarint(e.r)
		if err != nil {
			return 0, nil, err
		}
		if l > 1<<20 {
			return 0, nil, errors.New("Nachricht zu groß")
		}
		p := make([]byte, l)
		_, err = io.ReadFull(e.r, p)
		return int(t), p, err
	}
	f, err := e.readFrame()
	if err != nil {
		return 0, nil, err
	}
	p, err := e.rx.Decrypt(nil, nil, f)
	if err != nil {
		return 0, nil, err
	}
	if len(p) < 4 || int(p[2])<<8|int(p[3]) != len(p)-4 {
		return 0, nil, errors.New("beschädigte Nachricht")
	}
	return int(p[0])<<8 | int(p[1]), p[4:], nil
}

// event meldet dem Echo, wie weit die Frage ist; kv sind Name und Wert abwechselnd.
func (e *echoConn) event(typ int, kv ...string) error {
	var b pbuf
	b.uint(1, uint64(typ))
	for i := 0; i+1 < len(kv); i += 2 {
		var d pbuf
		d.str(1, kv[i])
		d.str(2, kv[i+1])
		b.bytes(2, d)
	}
	return e.send(msgVoiceEvent, b)
}

func (e *echoConn) subscribe(on bool) error {
	var b pbuf
	if on {
		b.uint(1, 1)
		b.uint(2, 4) // Ton über diese Verbindung (API_AUDIO)
	}
	return e.send(msgSubscribeVoice, b)
}
