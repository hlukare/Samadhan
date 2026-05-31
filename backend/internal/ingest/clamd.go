package ingest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"
)

// ClamdClient speaks clamd's INSTREAM wire protocol.
//
// The full protocol surface is documented in the clamd man page; we use
// only the two commands we need: INSTREAM (scan bytes) and PING (health).
// We deliberately do NOT pool TCP connections — each scan opens a fresh
// connection so a half-broken socket can't poison subsequent calls.
type ClamdClient struct {
	addr    string
	timeout time.Duration
}

// NewClamdClient constructs a client targeting addr (e.g.
// "samadhan-clamav:3310"). The timeout caps individual TCP operations so
// a stalled clamd can't deadlock the calling ingestion adapter.
func NewClamdClient(addr string, timeout time.Duration) *ClamdClient {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &ClamdClient{addr: addr, timeout: timeout}
}

// NewClamdFromEnv builds a client from CLAMD_ADDR and CLAMD_TIMEOUT_SECONDS.
// Returns nil + nil when CLAMD_ADDR is unset, which lets services run
// without clamd in dev (the attachments helper treats nil as
// "scanner unavailable" and rejects every attachment fail-closed).
func NewClamdFromEnv() (*ClamdClient, error) {
	addr := strings.TrimSpace(os.Getenv("CLAMD_ADDR"))
	if addr == "" {
		return nil, nil
	}
	timeout := 30 * time.Second
	return NewClamdClient(addr, timeout), nil
}

// Verdict is a scan result.
type Verdict struct {
	Clean       bool   // true = no virus
	VirusName   string // populated when Clean is false
	Description string // raw clamd reply for logs
}

// Ping verifies clamd is reachable + accepting commands. Returns nil on
// "PONG"; any other reply (or transport error) becomes a descriptive error.
func (c *ClamdClient) Ping(ctx context.Context) error {
	if c == nil {
		return errors.New("clamd client is nil")
	}
	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(c.timeout))
	if _, err := conn.Write([]byte("zPING\x00")); err != nil {
		return fmt.Errorf("clamd ping write: %w", err)
	}
	reply, err := readNullTerminated(conn)
	if err != nil {
		return fmt.Errorf("clamd ping read: %w", err)
	}
	if reply != "PONG" {
		return fmt.Errorf("clamd ping unexpected reply: %q", reply)
	}
	return nil
}

// ScanStream runs clamd's INSTREAM against body. The reader is consumed in
// chunks (4-byte big-endian length prefix, then payload, terminated by a
// zero-length frame) so we never buffer the full attachment in memory.
//
// On the wire clamd answers exactly one line, of the form:
//
//	stream: OK
//	stream: Eicar-Test-Signature FOUND
//	stream: <error> ERROR
//
// We parse those three deterministic suffixes; anything else becomes an
// error so the caller can fail-closed.
func (c *ClamdClient) ScanStream(ctx context.Context, body io.Reader) (Verdict, error) {
	if c == nil {
		return Verdict{}, errors.New("clamd client is nil")
	}
	conn, err := c.dial(ctx)
	if err != nil {
		return Verdict{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(c.timeout))

	if _, err := conn.Write([]byte("zINSTREAM\x00")); err != nil {
		return Verdict{}, fmt.Errorf("clamd write INSTREAM: %w", err)
	}

	// 64 KB chunks — large enough to amortise the framing overhead, small
	// enough to keep memory flat.
	const chunkSize = 64 * 1024
	buf := make([]byte, chunkSize)
	for {
		n, readErr := io.ReadFull(body, buf)
		if n > 0 {
			var hdr [4]byte
			binary.BigEndian.PutUint32(hdr[:], uint32(n))
			if _, err := conn.Write(hdr[:]); err != nil {
				return Verdict{}, fmt.Errorf("clamd write chunk header: %w", err)
			}
			if _, err := conn.Write(buf[:n]); err != nil {
				return Verdict{}, fmt.Errorf("clamd write chunk body: %w", err)
			}
		}
		if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {
			break
		}
		if readErr != nil {
			return Verdict{}, fmt.Errorf("clamd read source: %w", readErr)
		}
	}
	// Terminate the stream with a zero-length frame.
	if _, err := conn.Write([]byte{0, 0, 0, 0}); err != nil {
		return Verdict{}, fmt.Errorf("clamd write terminator: %w", err)
	}

	reply, err := readNullTerminated(conn)
	if err != nil {
		return Verdict{}, fmt.Errorf("clamd read reply: %w", err)
	}
	return parseScanReply(reply)
}

// dial establishes a TCP connection honouring the configured timeout and
// the caller's context. We do NOT keep the connection open after a scan —
// fresh socket per scan keeps clamd's per-connection state simple.
func (c *ClamdClient) dial(ctx context.Context) (net.Conn, error) {
	d := net.Dialer{Timeout: c.timeout}
	conn, err := d.DialContext(ctx, "tcp", c.addr)
	if err != nil {
		return nil, fmt.Errorf("clamd dial %s: %w", c.addr, err)
	}
	return conn, nil
}

// readNullTerminated reads until the first \x00 byte and returns the
// preceding bytes as a string. clamd's z-prefixed commands answer with a
// null-terminated line, which is friendlier to bufio than the newline form.
func readNullTerminated(r io.Reader) (string, error) {
	br := bufio.NewReader(r)
	out, err := br.ReadBytes(0)
	if err != nil {
		return "", err
	}
	// Strip the terminator and any incidental whitespace.
	return strings.TrimSpace(string(bytes.TrimSuffix(out, []byte{0}))), nil
}

// parseScanReply turns the wire string into a Verdict. The reply always
// starts with "stream: " — anything else means clamd is misconfigured and
// we surface a hard error so the caller fail-closes the attachment.
func parseScanReply(reply string) (Verdict, error) {
	const prefix = "stream: "
	if !strings.HasPrefix(reply, prefix) {
		return Verdict{}, fmt.Errorf("clamd unexpected reply: %q", reply)
	}
	body := strings.TrimSpace(strings.TrimPrefix(reply, prefix))
	switch {
	case body == "OK":
		return Verdict{Clean: true, Description: reply}, nil
	case strings.HasSuffix(body, " FOUND"):
		name := strings.TrimSuffix(body, " FOUND")
		return Verdict{Clean: false, VirusName: name, Description: reply}, nil
	case strings.HasSuffix(body, " ERROR"):
		return Verdict{}, fmt.Errorf("clamd reported error: %s", strings.TrimSuffix(body, " ERROR"))
	default:
		return Verdict{}, fmt.Errorf("clamd unparseable reply body: %q", body)
	}
}
