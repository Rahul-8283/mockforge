package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/proxy"
)

const defaultShutdownTimeout = 5 * time.Second

// WrapOptions configures a wrapped proxy + child subprocess session.
type WrapOptions struct {
	Config            config.Config
	ConfigDir         string
	ChildArgs         []string
	NoTUI             bool
	LogLevel          string
	BaseEnv           []string
	WorkDir           string
	Stdin             io.Reader
	Stdout            io.Writer
	Stderr            io.Writer
	LogWriter         io.Writer
	UpstreamTLSConfig *tls.Config // Optional override for testing.
	SystemRootsPEM    []byte      // Optional override for testing.
}

// RunWrap orchestrates config/CA validation, proxy binding, scoped child execution,
// and bounded graceful shutdown, returning the child's exit code.
func RunWrap(ctx context.Context, opts WrapOptions) (int, error) {
	if len(opts.ChildArgs) == 0 {
		return 1, errors.New("wrap requires a child command")
	}

	root, err := ca.LoadRootCA(opts.ConfigDir)
	if err != nil {
		return 1, fmt.Errorf("Root CA not ready (%w); run `mockforge init` first", err)
	}
	if _, _, err := ca.EnsureBundle(root, opts.SystemRootsPEM); err != nil {
		return 1, fmt.Errorf("refresh merged CA bundle: %w", err)
	}

	minter, err := ca.NewLeafMinter(root, ca.LeafMinterOptions{})
	if err != nil {
		return 1, fmt.Errorf("initialize leaf cert minter: %w", err)
	}

	logOut := opts.LogWriter
	if logOut == nil {
		logOut = opts.Stderr
	}
	if logOut == nil {
		logOut = io.Discard
	}

	sink := newConsoleSink(logOut, opts.LogLevel)
	srv, err := proxy.NewServer(proxy.Options{
		ListenAddr:        opts.Config.Proxy.Listen,
		Allowlist:         opts.Config.Proxy.Allowlist,
		CertManager:       minter,
		UpstreamTLSConfig: opts.UpstreamTLSConfig,
		EventSink:         sink,
	})
	if err != nil {
		return 1, fmt.Errorf("create proxy server: %w", err)
	}

	boundAddr, err := srv.Listen()
	if err != nil {
		return 1, fmt.Errorf("%w (try passing --port <free_port>)", err)
	}

	baseEnv := opts.BaseEnv
	if baseEnv == nil {
		baseEnv = os.Environ()
	}
	childEnv, err := ca.WrappedEnv(baseEnv, root, boundAddr.String())
	if err != nil {
		_ = closeListenerServer(srv)
		return 1, fmt.Errorf("build wrapped environment: %w", err)
	}

	serveCtx, cancelServe := context.WithCancel(context.Background())
	defer cancelServe()

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(serveCtx)
	}()

	childCode, childErr := RunChild(ctx, ChildSpec{
		Args:   opts.ChildArgs,
		Env:    childEnv,
		Dir:    opts.WorkDir,
		Stdin:  opts.Stdin,
		Stdout: opts.Stdout,
		Stderr: opts.Stderr,
	})

	cancelServe()
	shutCtx, shutCancel := context.WithTimeout(context.Background(), defaultShutdownTimeout)
	defer shutCancel()
	shutErr := srv.Shutdown(shutCtx)

	if serveErr := <-serveErrCh; serveErr != nil && !errors.Is(serveErr, net.ErrClosed) {
		if childErr == nil {
			childErr = serveErr
		}
	}
	if shutErr != nil && childErr == nil {
		childErr = shutErr
	}

	if childErr != nil && childCode == 0 {
		childCode = 1
	}
	return childCode, childErr
}

func closeListenerServer(srv *proxy.Server) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return srv.Shutdown(ctx)
}

func newConsoleSink(w io.Writer, logLevel string) proxy.EventSink {
	var mu sync.Mutex
	verbose := strings.EqualFold(logLevel, "debug")

	return proxy.EventSinkFunc(func(ev proxy.TrafficEvent) {
		if !verbose && ev.Disposition == proxy.DispositionPassthrough {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if ev.ErrorSummary != "" {
			_, _ = fmt.Fprintf(w, "[mockforge] %s %s %s %s status=%d latency=%dms err=%s\n",
				ev.Disposition, ev.Protocol, ev.Method, ev.Host+ev.Path, ev.Status, ev.LatencyMS, ev.ErrorSummary)
			return
		}
		_, _ = fmt.Fprintf(w, "[mockforge] %s %s %s %s status=%d latency=%dms\n",
			ev.Disposition, ev.Protocol, ev.Method, ev.Host+ev.Path, ev.Status, ev.LatencyMS)
	})
}
