package transport

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"sync"
)

// RFC 854, 856, 857, 858, 1073 and 1091. The parser keeps state across TCP
// reads, including escaped IAC, split CR NUL and subnegotiation boundaries.
const (
	tnSE   = 240
	tnSB   = 250
	tnWill = 251
	tnWont = 252
	tnDo   = 253
	tnDont = 254
	tnIAC  = 255

	tnBinary = 0
	tnEcho   = 1
	tnSGA    = 3
	tnType   = 24
	tnNAWS   = 31
)

const (
	dataState byte = iota
	commandState
	optionState
	subState
	subCommandState
)

type telnet struct {
	conn net.Conn
	term string

	// Only the reader advances the parser.
	state   byte
	command byte
	sub     [2]byte
	subLen  int
	cr      bool
	remote  [256]bool

	// Option replies, application data and resizes share a single writer.
	mu         sync.Mutex
	local      [256]bool
	cols, rows int
}

func openTelnet(ctx context.Context, c Config, cb Callbacks) (endpoint, error) {
	if c.Port == 0 {
		c.Port = 23
	}
	addr, err := address(c.Host, c.Port)
	if err != nil {
		return endpoint{}, err
	}
	conn, err := dialTCP(ctx, c, addr, cb, 0)
	if err != nil {
		return endpoint{}, err
	}
	t := &telnet{conn: conn, term: c.Term, cols: c.Cols, rows: c.Rows}
	return endpoint{in: t, out: t, resize: t.resize, close: conn.Close}, nil
}

func (t *telnet) send(data []byte) error {
	n, err := t.conn.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

func escapeIAC(data []byte) []byte {
	if bytes.IndexByte(data, tnIAC) < 0 {
		return data
	}
	return bytes.ReplaceAll(data, []byte{tnIAC}, []byte{tnIAC, tnIAC})
}

func (t *telnet) Write(data []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(data)
	if !t.local[tnBinary] && bytes.IndexByte(data, '\r') >= 0 {
		// xterm sends CR for Enter. Preserve existing CR LF in pasted text.
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\r"))
		data = bytes.ReplaceAll(data, []byte("\r"), []byte("\r\n"))
	}
	if err := t.send(escapeIAC(data)); err != nil {
		return 0, err
	}
	return n, nil
}

func (t *telnet) subReply(option byte, value []byte) error {
	data := append([]byte{tnIAC, tnSB, option}, escapeIAC(value)...)
	return t.send(append(data, tnIAC, tnSE))
}

func (t *telnet) sendSize() error {
	if !t.local[tnNAWS] {
		return nil
	}
	var buf [4]byte
	binary.BigEndian.PutUint16(buf[:2], uint16(t.cols))
	binary.BigEndian.PutUint16(buf[2:], uint16(t.rows))
	return t.subReply(tnNAWS, buf[:])
}

func (t *telnet) resize(cols, rows int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cols, t.rows = cols, rows
	return t.sendSize()
}

func (t *telnet) negotiate(option byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch t.command {
	case tnDo:
		if t.local[option] {
			return nil
		}
		switch option {
		case tnBinary, tnSGA, tnType, tnNAWS:
			t.local[option] = true
			if err := t.send([]byte{tnIAC, tnWill, option}); err != nil {
				return err
			}
			if option == tnNAWS {
				return t.sendSize()
			}
		default:
			return t.send([]byte{tnIAC, tnWont, option})
		}
	case tnDont:
		if t.local[option] {
			t.local[option] = false
			return t.send([]byte{tnIAC, tnWont, option})
		}
	case tnWill:
		if t.remote[option] {
			return nil
		}
		switch option {
		case tnBinary, tnEcho, tnSGA:
			t.remote[option] = true
			return t.send([]byte{tnIAC, tnDo, option})
		default:
			return t.send([]byte{tnIAC, tnDont, option})
		}
	case tnWont:
		if t.remote[option] {
			t.remote[option] = false
			return t.send([]byte{tnIAC, tnDont, option})
		}
	}
	return nil
}

func (t *telnet) finishSub() error {
	if t.subLen != 2 || t.sub != [2]byte{tnType, 1} {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.local[tnType] {
		return t.subReply(tnType, append([]byte{0}, t.term...))
	}
	return nil
}

func (t *telnet) decode(c byte) (bool, error) {
	switch t.state {
	case dataState:
		if c == tnIAC {
			t.state = commandState
		} else {
			padding := t.cr && c == 0
			t.cr = !t.remote[tnBinary] && c == '\r'
			return !padding, nil
		}
	case commandState:
		t.state = dataState
		switch c {
		case tnIAC:
			t.cr = false
			return true, nil
		case tnDo, tnDont, tnWill, tnWont:
			t.command, t.state = c, optionState
		case tnSB:
			t.subLen, t.state = 0, subState
		}
	case optionState:
		t.state = dataState
		return false, t.negotiate(c)
	case subState:
		if c == tnIAC {
			t.state = subCommandState
		} else if t.subLen < len(t.sub) {
			t.sub[t.subLen] = c
			t.subLen++
		} else {
			t.subLen = len(t.sub) + 1
		}
	case subCommandState:
		if c == tnSE {
			t.state = dataState
			return false, t.finishSub()
		}
		// We only accept TTYPE SEND. Other payloads, including escaped
		// 0xff, can be skipped without allocating an unbounded buffer.
		t.subLen, t.state = len(t.sub)+1, subState
	}
	return false, nil
}

func (t *telnet) Read(p []byte) (int, error) {
	for len(p) > 0 {
		n, err := t.conn.Read(p)
		out := 0
		for _, b := range p[:n] {
			keep, decodeErr := t.decode(b)
			if decodeErr != nil {
				return out, decodeErr
			}
			if keep {
				p[out] = b
				out++
			}
		}
		if out > 0 || err != nil {
			return out, err
		}
	}
	return 0, nil
}
