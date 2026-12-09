//go:build xugu_integration

package xuguintegration_test

import (
	"bytes"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
)

// commitFault selects which AC-08 failure to inject.
type commitFault int

const (
	// faultNone forwards both directions untouched; used to prove the relay
	// itself does not perturb normal behaviour.
	faultNone commitFault = iota
	// faultDropCommitReply forwards "Commit;" to the server and then tears the
	// connection down without delivering the response. The server may or may not
	// have applied the commit; the client must not be told it succeeded, and must
	// not retry.
	faultDropCommitReply
	// faultDropAfterCommit lets the commit complete normally, then breaks the
	// connection on the next exchange. The commit is confirmed but the session
	// cannot be cleaned up.
	faultDropAfterCommit
)

// relay is a TCP proxy that can inject the commit-time failures AC-08 requires.
//
// A relay is necessary because the failure has to happen on the wire: making the
// statement fail at the server would exercise the "rolled back" branch instead of
// "reply lost", and closing before the commit means the server never committed.
type relay struct {
	ln       net.Listener
	upstream string
	fault    commitFault

	mu          sync.Mutex
	connections int
	// faultFired ensures the injected failure happens at most once per relay.
	faultFired bool
	// commitPending is set once a Commit; frame has been written upstream, so the
	// downstream pump knows the next response belongs to that commit.
	commitPending atomic.Bool
	// dropReply makes the downstream pump stop forwarding and close, so the
	// commit reply never reaches the client.
	dropReply atomic.Bool
}

func newRelay(t *testing.T, upstream string, fault commitFault) *relay {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("relay listen: %v", err)
	}
	r := &relay{ln: ln, upstream: upstream, fault: fault}
	t.Cleanup(func() { _ = ln.Close() })
	go r.serve()
	return r
}

// DSN rewrites the original DSN so the client dials the relay instead of the
// real server. Both IP and Port must point at the relay listener.
func (r *relay) DSN(base string) string {
	host, port, err := net.SplitHostPort(r.ln.Addr().String())
	if err != nil {
		panic("relay address: " + err.Error())
	}
	out := replaceDSNField(base, "IP", host)
	out = replaceDSNField(out, "Port", port)
	return out
}

func (r *relay) serve() {
	for {
		c, err := r.ln.Accept()
		if err != nil {
			return
		}
		go r.handle(c)
	}
}

func (r *relay) handle(client net.Conn) {
	defer client.Close()

	up, err := net.Dial("tcp4", r.upstream)
	if err != nil {
		return
	}
	defer up.Close()

	r.mu.Lock()
	r.connections++
	r.mu.Unlock()

	// client -> server, with commit detection.
	go r.pumpUpstream(client, up)
	r.pumpDownstream(up, client)
}

// pumpUpstream forwards client bytes to the server. When it sees a Commit;
// frame it can break the link instead of waiting for the reply.
func (r *relay) pumpUpstream(src, dst net.Conn) {
	buf := make([]byte, 32*1024)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if _, werr := dst.Write(chunk); werr != nil {
				return
			}
			if containsCommit(chunk) {
				r.commitPending.Store(true)
			}
			if r.fault == faultDropCommitReply && r.commitPending.Load() && r.claimFault() {
				// The commit frame has been forwarded upstream. Stop delivering
				// downstream bytes so the client never sees the commit reply, then
				// tear both halves down. Dropping inside this goroutine would race
				// with the downstream pump, so it checks dropReply instead.
				r.dropReply.Store(true)
				return
			}
		}
		if err != nil {
			if !isClosed(err) {
				_ = dst.Close()
			}
			return
		}
	}
}

// pumpDownstream forwards server bytes to the client. For faultDropAfterCommit it
// closes the link only after a commit frame has already been forwarded upstream,
// so login and the surrounding statements are untouched.
func (r *relay) pumpDownstream(src, dst net.Conn) {
	buf := make([]byte, 32*1024)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if r.dropReply.Load() {
				// The commit reply must never reach the client.
				_ = dst.Close()
				_ = src.Close()
				return
			}
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
			// Fire only once the commit has been written upstream; r.commitPending
			// is set by pumpUpstream when it sees the Commit; frame.
			if r.fault == faultDropAfterCommit && r.commitPending.Load() && r.claimFault() {
				_ = dst.Close()
				_ = src.Close()
				return
			}
		}
		if err != nil {
			if !isClosed(err) {
				_ = dst.Close()
			}
			return
		}
	}
}

// faultApplied reports whether the injected failure actually fired. Tests must
// assert this: without it, a passing test could simply mean the fault never
// triggered and the happy path ran instead.
func (r *relay) faultApplied() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.faultFired
}

func (r *relay) claimFault() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.faultFired {
		return false
	}
	r.faultFired = true
	return true
}

// containsCommit reports whether the bytes carry the literal "Commit;" that the
// driver encodes into the command frame.
func containsCommit(p []byte) bool {
	return bytes.Contains(p, []byte("Commit;"))
}

func isClosed(err error) bool {
	return err == io.EOF || err == io.ErrClosedPipe
}

// replaceDSNField rewrites one key=value pair in a semicolon-separated DSN,
// appending it when absent.
func replaceDSNField(dsn, key, value string) string {
	parts := splitDSN(dsn)
	found := false
	for i, p := range parts {
		k, _, ok := cutKV(p)
		if ok && equalFold(k, key) {
			parts[i] = key + "=" + value
			found = true
		}
	}
	if !found {
		parts = append(parts, key+"="+value)
	}
	return joinDSN(parts)
}

func splitDSN(dsn string) []string {
	var out []string
	cur := ""
	for _, c := range dsn {
		if c == ';' {
			if cur != "" {
				out = append(out, cur)
			}
			cur = ""
			continue
		}
		cur += string(c)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func joinDSN(parts []string) string {
	var b bytes.Buffer
	for i, p := range parts {
		if i > 0 {
			b.WriteByte(';')
		}
		b.WriteString(p)
	}
	return b.String()
}

// cutKV splits "k=v" without importing strings into every caller's namespace.
func cutKV(s string) (key, value string, ok bool) {
	idx := -1
	for i, c := range s {
		if c == '=' {
			idx = i
			break
		}
	}
	if idx <= 0 {
		return "", "", false
	}
	return s[:idx], s[idx+1:], true
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

var _ = strconv.Itoa
