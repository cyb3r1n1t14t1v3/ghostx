// Package proxyacct is a local SOCKS5 proxy that forwards to an upstream
// SOCKS5 server (the embedded xray instance) while accounting per-connection
// bytes and attributing connections to local processes via SO_PEERCRED.
package proxyacct

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ConnInfo is one tracked connection.
type ConnInfo struct {
	ID       uint64    `json:"id"`
	Net      string    `json:"network"` // tcp
	Process  string    `json:"process,omitempty"`
	PID      int       `json:"pid,omitempty"`
	UID      int       `json:"uid,omitempty"`
	Target   string    `json:"target"` // host:port or domain
	Upload   int64     `json:"upload"`
	Download int64     `json:"download"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end,omitempty"`
}

// Tracker keeps live and recent connections plus cumulative totals.
type Tracker struct {
	mu        sync.Mutex
	live      map[uint64]*ConnInfo
	recent    []ConnInfo // finished, newest first
	nextID    uint64
	Up        atomic.Int64
	Down      atomic.Int64
	maxRecent int
}

// NewTracker creates a tracker remembering the last maxRecent finished conns.
func NewTracker(maxRecent int) *Tracker {
	if maxRecent <= 0 {
		maxRecent = 200
	}
	return &Tracker{live: map[uint64]*ConnInfo{}, maxRecent: maxRecent}
}

func (t *Tracker) start(c *ConnInfo) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.nextID++
	c.ID = t.nextID
	c.Start = time.Now()
	t.live[c.ID] = c
	return c.ID
}

func (t *Tracker) finish(id uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c, ok := t.live[id]
	if !ok {
		return
	}
	delete(t.live, id)
	c.End = time.Now()
	t.recent = append([]ConnInfo{*c}, t.recent...)
	if len(t.recent) > t.maxRecent {
		t.recent = t.recent[:t.maxRecent]
	}
}

// Live returns the currently open connections.
func (t *Tracker) Live() []ConnInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]ConnInfo, 0, len(t.live))
	for _, c := range t.live {
		out = append(out, *c)
	}
	return out
}

// Recent returns recently closed connections, newest first.
func (t *Tracker) Recent() []ConnInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]ConnInfo, len(t.recent))
	copy(out, t.recent)
	return out
}

// Totals returns the cumulative up/down byte counts.
func (t *Tracker) Totals() (up, down int64) {
	return t.Up.Load(), t.Down.Load()
}

// Add records a byte delta on a connection and in the totals.
func (t *Tracker) Add(id uint64, up, down int64) {
	t.Up.Add(up)
	t.Down.Add(down)
	t.mu.Lock()
	if c, ok := t.live[id]; ok {
		c.Upload += up
		c.Download += down
	}
	t.mu.Unlock()
}

// target is a parsed SOCKS address.
type target struct {
	host string
	ip   net.IP
	port int
}

func (t *target) String() string {
	if t.ip == nil {
		return net.JoinHostPort(t.host, strconv.Itoa(t.port))
	}
	return net.JoinHostPort(t.ip.String(), strconv.Itoa(t.port))
}

// Server is the accounting SOCKS5 proxy.
type Server struct {
	ln       net.Listener
	upstream string // host:port of upstream SOCKS5
	tracker  *Tracker
	wg       sync.WaitGroup
	closed   atomic.Bool
}

// NewServer creates a proxy forwarding to upstream (host:port).
func NewServer(upstream string, tr *Tracker) *Server {
	return &Server{upstream: upstream, tracker: tr}
}

// Listen binds the proxy on addr and returns the listener.
func (s *Server) Listen(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.ln = ln
	return nil
}

// Addr returns the listening address.
func (s *Server) Addr() string {
	if s.ln == nil {
		return ""
	}
	return s.ln.Addr().String()
}

// ConnTracker returns the connection tracker.
func (s *Server) ConnTracker() *Tracker { return s.tracker }

// Serve accepts connections until Close.
func (s *Server) Serve() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			if s.closed.Load() || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(c)
		}()
	}
}

// Close stops the server.
func (s *Server) Close() error {
	s.closed.Store(true)
	var err error
	if s.ln != nil {
		err = s.ln.Close()
	}
	s.wg.Wait()
	return err
}

func (s *Server) handle(client net.Conn) {
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(30 * time.Second))

	// SOCKS5 greeting: expect no-auth (or no-accept) methods.
	var hdr [2]byte
	if _, err := io.ReadFull(client, hdr[:]); err != nil {
		return
	}
	if hdr[0] != 5 {
		return
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(client, methods); err != nil {
		return
	}
	// Reply: no authentication required.
	if _, err := client.Write([]byte{5, 0}); err != nil {
		return
	}

	// Request: CONNECT only.
	var req [4]byte
	if _, err := io.ReadFull(client, req[:]); err != nil {
		return
	}
	if req[1] != 1 { // command CONNECT
		_, _ = client.Write([]byte{5, 7, 0, 1})
		return
	}
	tgt, err := readAddr(client, req[3])
	if err != nil {
		_, _ = client.Write([]byte{5, 1, 0, 1})
		return
	}
	_ = client.SetDeadline(time.Time{})

	up, err := net.DialTimeout("tcp", s.upstream, 15*time.Second)
	if err != nil {
		_, _ = client.Write([]byte{5, 5, 0, 1})
		return
	}
	defer up.Close()

	// SOCKS5 greeting to upstream: version 5, one method, no auth.
	if _, err := up.Write([]byte{5, 1, 0}); err != nil {
		_, _ = client.Write([]byte{5, 1, 0, 1})
		return
	}
	var authResp [2]byte
	if _, err := io.ReadFull(up, authResp[:]); err != nil {
		_, _ = client.Write([]byte{5, 1, 0, 1})
		return
	}
	if authResp[0] != 5 || authResp[1] != 0 {
		_, _ = client.Write([]byte{5, 1, 0, 1})
		return
	}

	// Relay CONNECT to upstream (no auth, same target).
	buf := []byte{5, 1, 0}
	switch {
	case tgt.ip != nil && tgt.ip.To4() != nil:
		buf = append(buf, 1)
		buf = append(buf, tgt.ip.To4()...)
	case tgt.ip != nil:
		buf = append(buf, 4)
		buf = append(buf, tgt.ip.To16()...)
	default:
		if len(tgt.host) > 255 {
			_, _ = client.Write([]byte{5, 1, 0, 1})
			return
		}
		buf = append(buf, 3, byte(len(tgt.host)))
		buf = append(buf, tgt.host...)
	}
	var port [2]byte
	binary.BigEndian.PutUint16(port[:], uint16(tgt.port))
	buf = append(buf, port[0], port[1])
	if _, err := up.Write(buf); err != nil {
		_, _ = client.Write([]byte{5, 1, 0, 1})
		return
	}
	var resp [4]byte
	if _, err := io.ReadFull(up, resp[:]); err != nil {
		_, _ = client.Write([]byte{5, 1, 0, 1})
		return
	}
	if resp[1] != 0 {
		_, _ = client.Write([]byte{5, resp[1], 0, 1})
		return
	}
	// Consume the bound address reply.
	if _, err := readAddr(up, resp[3]); err != nil {
		_, _ = client.Write([]byte{5, 1, 0, 1})
		return
	}

	// Attribute the client process.
	procName, pid, uid := peerProcess(client)
	info := &ConnInfo{Net: "tcp", Target: tgt.String(), Process: procName, PID: pid, UID: uid}
	id := s.tracker.start(info)
	defer s.tracker.finish(id)

	// Bind reply to client.
	if _, err := client.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = countCopy(client, up, func(b int64) { s.tracker.Add(id, b, 0) })
		if tc, ok := up.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	_, _ = countCopy(up, client, func(b int64) { s.tracker.Add(id, 0, b) })
	<-done
}

func countCopy(dst, src net.Conn, fn func(int64)) (int64, error) {
	var total int64
	buf := make([]byte, 32*1024)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			w, werr := dst.Write(buf[:n])
			fn(int64(w))
			total += int64(w)
			if werr != nil {
				return total, werr
			}
		}
		if err != nil {
			return total, err
		}
	}
}

func readAddr(r net.Conn, atyp byte) (*target, error) {
	switch atyp {
	case 1:
		var b [4]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return nil, err
		}
		var port [2]byte
		if _, err := io.ReadFull(r, port[:]); err != nil {
			return nil, err
		}
		return &target{ip: net.IP(b[:]), port: int(binary.BigEndian.Uint16(port[:]))}, nil
	case 3:
		var lb [1]byte
		if _, err := io.ReadFull(r, lb[:]); err != nil {
			return nil, err
		}
		host := make([]byte, lb[0])
		if _, err := io.ReadFull(r, host); err != nil {
			return nil, err
		}
		var port [2]byte
		if _, err := io.ReadFull(r, port[:]); err != nil {
			return nil, err
		}
		return &target{host: string(host), port: int(binary.BigEndian.Uint16(port[:]))}, nil
	case 4:
		var b [16]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return nil, err
		}
		var port [2]byte
		if _, err := io.ReadFull(r, port[:]); err != nil {
			return nil, err
		}
		return &target{ip: net.IP(b[:]), port: int(binary.BigEndian.Uint16(port[:]))}, nil
	}
	return nil, fmt.Errorf("proxyacct: unknown address type %d", atyp)
}

// peerProcess resolves the process behind a local connection via SO_PEERCRED
// (Linux). Returns name, pid, uid; zeros when unavailable.
func peerProcess(c net.Conn) (string, int, int) {
	pc, ok := c.(*net.TCPConn)
	if !ok {
		return "", 0, 0
	}
	return peerProcessTCP(pc)
}

func procName(pid int) string {
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "comm"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
