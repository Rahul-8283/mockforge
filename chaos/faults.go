package chaos

import (
	"bytes"
	"net"
	"net/http"
	"strconv"
)

// WriteStatusFault writes an API-level status fault (such as 429 + Retry-After or 503).
func WriteStatusFault(w http.ResponseWriter, d Decision) {
	for k, v := range d.InjectHeaders {
		w.Header().Set(k, v)
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/json")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(d.InjectBody)))
	w.WriteHeader(d.InjectStatus)
	if len(d.InjectBody) > 0 {
		_, _ = w.Write(d.InjectBody)
	}
}

// CorruptJSON intentionally produces syntactically invalid JSON to test defensive client decoders.
func CorruptJSON(raw []byte) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 4 {
		cut := len(trimmed) / 2
		if cut < 2 {
			cut = 2
		}
		return append(bytes.Clone(trimmed[:cut]), []byte(`,"truncated":`)...)
	}
	return []byte(`{"corrupted":`)
}

// AbortConnection forces an immediate mid-stream connection reset:
//   - HTTP/2: panics with http.ErrAbortHandler so http2.Server emits RST_STREAM without closing sibling streams.
//   - HTTP/1.1: hijacks the raw socket, sets SO_LINGER=0 (TCP RST), and closes it.
func AbortConnection(w http.ResponseWriter, r *http.Request) {
	if r != nil && r.ProtoMajor == 2 {
		panic(http.ErrAbortHandler)
	}

	rc := http.NewResponseController(w)
	conn, _, err := rc.Hijack()
	if err != nil {
		panic(http.ErrAbortHandler)
	}

	setTCPLingerZero(conn)
	_ = conn.Close()
}

// ServeMidBodyTCPReset sends headers and partial body bytes, flushes, then aborts the connection.
func ServeMidBodyTCPReset(w http.ResponseWriter, r *http.Request, status int, headers map[string]string, body []byte) {
	if status == 0 {
		status = http.StatusOK
	}
	for k, v := range headers {
		w.Header().Set(k, v)
	}
	w.WriteHeader(status)

	partial := body
	if len(partial) > 2 {
		partial = partial[:len(partial)/2]
	} else if len(partial) == 0 {
		partial = []byte(`{"partial":`)
	}
	_, _ = w.Write(partial)

	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	AbortConnection(w, r)
}

func setTCPLingerZero(conn net.Conn) {
	for cur := conn; cur != nil; {
		if tcp, ok := cur.(*net.TCPConn); ok {
			_ = tcp.SetLinger(0)
			return
		}
		unwrapper, ok := cur.(interface{ NetConn() net.Conn })
		if !ok {
			return
		}
		cur = unwrapper.NetConn()
	}
}
