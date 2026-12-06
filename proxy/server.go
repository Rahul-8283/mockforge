package proxy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Rahul-8283/mockforge/ca"
	"golang.org/x/net/http2"
)

const (
	defaultListenAddr        = "127.0.0.1:8899"
	defaultDialTimeout       = 10 * time.Second
	defaultHandshakeTimeout  = 10 * time.Second
	defaultReadHeaderTimeout = 15 * time.Second
	streamCopyBufSize        = 32 * 1024
)

var hopByHopHeaders = map[string]struct{}{
	"connection":          {},
	"keep-alive":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
	"proxy-connection":    {},
	"te":                  {},
	"trailers":            {},
	"transfer-encoding":   {},
	"upgrade":             {},
}

// Options configures the MITM proxy server.
type Options struct {
	ListenAddr          string
	Allowlist           []string
	CertManager         *ca.LeafMinter
	UpstreamTLSConfig   *tls.Config
	UpstreamDialContext func(ctx context.Context, network, addr string) (net.Conn, error)
	EventSink           EventSink
	Interceptor         func(next http.Handler) http.Handler
	DialTimeout         time.Duration
	HandshakeTimeout    time.Duration
	ReadHeaderTimeout   time.Duration
}

// Server implements an explicit HTTP/HTTPS CONNECT proxy with allowlist-based
// TLS MITM termination, raw TCP passthrough, HTTP/2 ALPN, and unbuffered SSE streaming.
type Server struct {
	listenAddr        string
	allowlist         *Allowlist
	minter            *ca.LeafMinter
	sink              EventSink
	dialTimeout       time.Duration
	handshakeTimeout  time.Duration
	readHeaderTimeout time.Duration

	transport   *http.Transport
	httpServer  *http.Server
	h2Server    *http2.Server
	mitmHandler http.Handler

	mu       sync.Mutex
	listener net.Listener
	baseCtx  context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

// NewServer constructs a configured MITM proxy Server without binding a socket yet.
func NewServer(opts Options) (*Server, error) {
	addr := strings.TrimSpace(opts.ListenAddr)
	if addr == "" {
		addr = defaultListenAddr
	}
	allowlist := NewAllowlist(opts.Allowlist)
	if len(opts.Allowlist) > 0 && opts.CertManager == nil {
		return nil, errors.New("CertManager is required when proxy allowlist is non-empty")
	}

	dialTimeout := opts.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = defaultDialTimeout
	}
	handshakeTimeout := opts.HandshakeTimeout
	if handshakeTimeout <= 0 {
		handshakeTimeout = defaultHandshakeTimeout
	}
	readHeaderTimeout := opts.ReadHeaderTimeout
	if readHeaderTimeout <= 0 {
		readHeaderTimeout = defaultReadHeaderTimeout
	}

	sink := opts.EventSink
	if sink == nil {
		sink = nopSink{}
	}

	var tlsCfg *tls.Config
	if opts.UpstreamTLSConfig != nil {
		tlsCfg = opts.UpstreamTLSConfig.Clone()
	}

	dialFn := opts.UpstreamDialContext
	if dialFn == nil {
		dialFn = (&net.Dialer{
			Timeout:   dialTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext
	}

	transport := &http.Transport{
		DialContext:           dialFn,
		TLSClientConfig:       tlsCfg,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   handshakeTimeout,
		ExpectContinueTimeout: 1 * time.Second,
	}

	s := &Server{
		listenAddr:        addr,
		allowlist:         allowlist,
		minter:            opts.CertManager,
		sink:              sink,
		dialTimeout:       dialTimeout,
		handshakeTimeout:  handshakeTimeout,
		readHeaderTimeout: readHeaderTimeout,
		transport:         transport,
		h2Server:          &http2.Server{},
	}

	baseForwarder := http.HandlerFunc(s.forwardHTTP)
	if opts.Interceptor != nil {
		s.mitmHandler = opts.Interceptor(baseForwarder)
	} else {
		s.mitmHandler = baseForwarder
	}

	return s, nil
}

// Listen binds the proxy TCP listener synchronously so port conflicts fail fast.
func (s *Server) Listen() (net.Addr, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil {
		return s.listener.Addr(), nil
	}
	ln, err := net.Listen("tcp", s.listenAddr)
	if err != nil {
		return nil, fmt.Errorf("listen proxy on %q: %w", s.listenAddr, err)
	}
	s.listener = ln
	return ln.Addr(), nil
}

// Serve accepts incoming proxy connections until ctx is cancelled or Shutdown is called.
func (s *Server) Serve(ctx context.Context) error {
	if _, err := s.Listen(); err != nil {
		return err
	}

	s.mu.Lock()
	s.baseCtx, s.cancel = context.WithCancel(ctx)
	ln := s.listener
	s.httpServer = &http.Server{
		Handler:           http.HandlerFunc(s.serveProxy),
		ReadHeaderTimeout: s.readHeaderTimeout,
		BaseContext:       func(net.Listener) context.Context { return s.baseCtx },
	}
	srv := s.httpServer
	s.mu.Unlock()

	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown gracefully stops accepting connections and drains active tunnels within ctx.
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	cancel := s.cancel
	srv := s.httpServer
	ln := s.listener
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	var err error
	if srv != nil {
		err = srv.Shutdown(ctx)
	} else if ln != nil {
		err = ln.Close()
	}

	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		if err == nil {
			err = ctx.Err()
		}
	}

	s.transport.CloseIdleConnections()
	return err
}

func (s *Server) serveProxy(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		s.handleConnect(w, r)
		return
	}
	s.handlePlainProxyHTTP(w, r)
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	host, port, err := SplitAuthority(r.Host, "")
	if err != nil {
		http.Error(w, "invalid CONNECT target", http.StatusBadRequest)
		s.emit(TrafficEvent{
			Timestamp:    time.Now().UTC(),
			Protocol:     "TCP",
			Host:         r.Host,
			Method:       http.MethodConnect,
			Status:       http.StatusBadRequest,
			Disposition:  DispositionError,
			ErrorSummary: err.Error(),
		})
		return
	}

	if !s.allowlist.Allows(host) || s.minter == nil {
		s.handlePassthrough(w, r, host, port)
		return
	}
	s.handleMITM(w, host)
}

func (s *Server) handlePassthrough(w http.ResponseWriter, r *http.Request, host, port string) {
	start := time.Now()
	target := net.JoinHostPort(host, port)

	upConn, err := (&net.Dialer{Timeout: s.dialTimeout}).DialContext(r.Context(), "tcp", target)
	if err != nil {
		http.Error(w, "upstream dial failed", http.StatusBadGateway)
		s.emit(TrafficEvent{
			Timestamp:    time.Now().UTC(),
			Protocol:     "TCP",
			Host:         host,
			Method:       http.MethodConnect,
			Status:       http.StatusBadGateway,
			LatencyMS:    time.Since(start).Milliseconds(),
			Disposition:  DispositionError,
			ErrorSummary: err.Error(),
		})
		return
	}

	hijacker, ok := w.(http.Hijacker)
	if !ok {
		_ = upConn.Close()
		http.Error(w, "hijacking not supported", http.StatusInternalServerError)
		return
	}
	clientConn, bufRW, err := hijacker.Hijack()
	if err != nil {
		_ = upConn.Close()
		http.Error(w, "hijack failed", http.StatusInternalServerError)
		return
	}

	if _, err := io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		_ = clientConn.Close()
		_ = upConn.Close()
		return
	}

	var clientReader io.Reader = clientConn
	if bufRW != nil && bufRW.Reader.Buffered() > 0 {
		clientReader = io.MultiReader(bufRW.Reader, clientConn)
	}

	s.emit(TrafficEvent{
		Timestamp:   time.Now().UTC(),
		Protocol:    "TCP",
		Host:        host,
		Method:      http.MethodConnect,
		Status:      http.StatusOK,
		LatencyMS:   time.Since(start).Milliseconds(),
		Disposition: DispositionPassthrough,
	})

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		stop := context.AfterFunc(s.serverContext(), func() {
			_ = clientConn.Close()
			_ = upConn.Close()
		})
		defer stop()
		bridgeTCP(clientConn, clientReader, upConn)
	}()
}

func bridgeTCP(clientConn net.Conn, clientReader io.Reader, upConn net.Conn) {
	defer clientConn.Close()
	defer upConn.Close()

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		_, _ = io.Copy(upConn, clientReader)
		closeWrite(upConn)
	}()

	go func() {
		defer wg.Done()
		_, _ = io.Copy(clientConn, upConn)
		closeWrite(clientConn)
	}()

	wg.Wait()
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}

func (s *Server) handleMITM(w http.ResponseWriter, host string) {
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijacking not supported", http.StatusInternalServerError)
		return
	}
	rawConn, bufRW, err := hijacker.Hijack()
	if err != nil {
		http.Error(w, "hijack failed", http.StatusInternalServerError)
		return
	}

	if _, err := io.WriteString(rawConn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		_ = rawConn.Close()
		return
	}

	wrappedConn := rawConn
	if bufRW != nil && bufRW.Reader.Buffered() > 0 {
		wrappedConn = &bufferedConn{Conn: rawConn, r: io.MultiReader(bufRW.Reader, rawConn)}
	}

	tlsConn := tls.Server(wrappedConn, &tls.Config{
		GetCertificate: s.minter.GetCertificateFunc(host),
		NextProtos:     []string{"h2", "http/1.1"},
	})

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		stop := context.AfterFunc(s.serverContext(), func() {
			_ = tlsConn.Close()
		})
		defer stop()

		hsCtx, cancel := context.WithTimeout(s.serverContext(), s.handshakeTimeout)
		err := tlsConn.HandshakeContext(hsCtx)
		cancel()
		if err != nil {
			_ = tlsConn.Close()
			s.emit(TrafficEvent{
				Timestamp:    time.Now().UTC(),
				Protocol:     "TLS",
				Host:         host,
				Method:       http.MethodConnect,
				Disposition:  DispositionError,
				ErrorSummary: fmt.Sprintf("TLS handshake failed (ensure client uses mockforge wrap CA env vars): %v", err),
			})
			return
		}

		if tlsConn.ConnectionState().NegotiatedProtocol == "h2" {
			s.h2Server.ServeConn(tlsConn, &http2.ServeConnOpts{
				Context: s.serverContext(),
				Handler: s.mitmHandler,
			})
			_ = tlsConn.Close()
			return
		}

		ln := newSingleConnListener(tlsConn)
		h1Srv := &http.Server{
			Handler:           s.mitmHandler,
			ReadHeaderTimeout: s.readHeaderTimeout,
			BaseContext:       func(net.Listener) context.Context { return s.serverContext() },
		}
		var h1ShutOnce sync.Once
		h1ShutDone := make(chan struct{})
		shutdownH1 := func() {
			h1ShutOnce.Do(func() {
				defer close(h1ShutDone)
				shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = h1Srv.Shutdown(shutCtx)
			})
		}
		stopH1 := context.AfterFunc(s.serverContext(), shutdownH1)
		_ = h1Srv.Serve(ln)
		if !stopH1() {
			<-h1ShutDone
		}
		_ = ln.Close()
		_ = tlsConn.Close()
	}()
}

func (s *Server) handlePlainProxyHTTP(w http.ResponseWriter, r *http.Request) {
	if !r.URL.IsAbs() && r.Host == "" {
		http.Error(w, "invalid proxy request", http.StatusBadRequest)
		return
	}
	if r.URL.Scheme == "" {
		r.URL.Scheme = "http"
	}
	if r.URL.Host == "" {
		r.URL.Host = r.Host
	}

	host, _, err := SplitAuthority(r.URL.Host, "80")
	if err != nil {
		http.Error(w, "invalid host", http.StatusBadRequest)
		return
	}

	if s.allowlist.Allows(host) {
		s.mitmHandler.ServeHTTP(w, r)
		return
	}
	s.forwardRawHTTP(w, r, DispositionPassthrough)
}

func (s *Server) forwardHTTP(w http.ResponseWriter, r *http.Request) {
	s.forwardRawHTTP(w, r, DispositionForwarded)
}

func (s *Server) forwardRawHTTP(w http.ResponseWriter, r *http.Request, okDisposition Disposition) {
	start := time.Now()
	outURL := *r.URL
	if outURL.Scheme == "" {
		outURL.Scheme = "https"
	}
	if outURL.Host == "" {
		outURL.Host = r.Host
	}

	outReq, err := http.NewRequestWithContext(r.Context(), r.Method, outURL.String(), r.Body)
	if err != nil {
		http.Error(w, "invalid upstream request", http.StatusBadRequest)
		return
	}
	outReq.ContentLength = r.ContentLength
	copyHeadersWithoutHopByHop(outReq.Header, r.Header)

	resp, err := s.transport.RoundTrip(outReq)
	if err != nil {
		if reporter, ok := w.(interface{ MarkStreamAborted(error) }); ok {
			reporter.MarkStreamAborted(err)
		}
		http.Error(w, "upstream request failed", http.StatusBadGateway)
		s.emit(TrafficEvent{
			Timestamp:    time.Now().UTC(),
			Protocol:     r.Proto,
			Host:         outURL.Host,
			Method:       r.Method,
			Path:         outURL.Path,
			Status:       http.StatusBadGateway,
			LatencyMS:    time.Since(start).Milliseconds(),
			Disposition:  DispositionError,
			ErrorSummary: err.Error(),
		})
		return
	}
	defer resp.Body.Close()

	copyHeadersWithoutHopByHop(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)

	flusher, canFlush := w.(http.Flusher)
	if canFlush {
		flusher.Flush()
	}

	var streamReadErr error
	buf := make([]byte, streamCopyBufSize)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				if reporter, ok := w.(interface{ MarkStreamAborted(error) }); ok {
					reporter.MarkStreamAborted(writeErr)
				}
				s.emit(TrafficEvent{
					Timestamp:    time.Now().UTC(),
					Protocol:     r.Proto,
					Host:         outURL.Host,
					Method:       r.Method,
					Path:         outURL.Path,
					Status:       resp.StatusCode,
					LatencyMS:    time.Since(start).Milliseconds(),
					Disposition:  okDisposition,
					ErrorSummary: "client disconnected mid-stream",
				})
				return
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				streamReadErr = readErr
				if reporter, ok := w.(interface{ MarkStreamAborted(error) }); ok {
					reporter.MarkStreamAborted(readErr)
				}
			}
			break
		}
	}

	errSummary := ""
	disp := okDisposition
	if streamReadErr != nil {
		disp = DispositionError
		errSummary = streamReadErr.Error()
	} else if r.Context().Err() != nil {
		errSummary = "client cancelled stream"
	}
	s.emit(TrafficEvent{
		Timestamp:    time.Now().UTC(),
		Protocol:     r.Proto,
		Host:         outURL.Host,
		Method:       r.Method,
		Path:         outURL.Path,
		Status:       resp.StatusCode,
		LatencyMS:    time.Since(start).Milliseconds(),
		Disposition:  disp,
		ErrorSummary: errSummary,
	})
}

func copyHeadersWithoutHopByHop(dst, src http.Header) {
	connTokens := make(map[string]struct{})
	for _, val := range src.Values("Connection") {
		for _, field := range strings.Split(val, ",") {
			if f := strings.ToLower(strings.TrimSpace(field)); f != "" {
				connTokens[f] = struct{}{}
			}
		}
	}

	for k, vals := range src {
		lower := strings.ToLower(k)
		if _, isHop := hopByHopHeaders[lower]; isHop {
			continue
		}
		if _, isConn := connTokens[lower]; isConn {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func (s *Server) serverContext() context.Context {
	s.mu.Lock()
	ctx := s.baseCtx
	s.mu.Unlock()
	if ctx != nil {
		return ctx
	}
	return context.Background()
}

func (s *Server) emit(ev TrafficEvent) {
	s.sink.Emit(ev)
}

type bufferedConn struct {
	net.Conn
	r io.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) {
	return b.r.Read(p)
}

type singleConnListener struct {
	conn   net.Conn
	ch     chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newSingleConnListener(c net.Conn) *singleConnListener {
	ch := make(chan net.Conn, 1)
	ch <- c
	return &singleConnListener{
		conn:   c,
		ch:     ch,
		closed: make(chan struct{}),
	}
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	select {
	case c, ok := <-l.ch:
		if !ok {
			return nil, net.ErrClosed
		}
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *singleConnListener) Close() error {
	l.once.Do(func() {
		close(l.closed)
	})
	return nil
}

func (l *singleConnListener) Addr() net.Addr {
	return l.conn.LocalAddr()
}
