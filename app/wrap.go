package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/chaos"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/matcher"
	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/state"
	"github.com/Rahul-8283/mockforge/store"
	"github.com/Rahul-8283/mockforge/synth"
	"github.com/Rahul-8283/mockforge/tui"
	"github.com/Rahul-8283/mockforge/webhook"
)

const defaultShutdownTimeout = 5 * time.Second

// WrapOptions configures a wrapped proxy + child subprocess session.
type WrapOptions struct {
	Config              config.Config
	ConfigPath          string
	ConfigDir           string
	ChildArgs           []string
	NoTUI               bool
	FastStream          bool
	LogLevel            string
	BaseEnv             []string
	WorkDir             string
	Stdin               io.Reader
	Stdout              io.Writer
	Stderr              io.Writer
	LogWriter           io.Writer
	UpstreamTLSConfig   *tls.Config // Optional override for testing.
	SystemRootsPEM      []byte      // Optional override for testing.
	SkipLoopbackNoProxy bool        // Optional override for loopback E2E smoke tests.
}

// ProxyOptions configures a standalone proxy session (e.g., record or replay).
type ProxyOptions struct {
	Config            config.Config
	ConfigPath        string
	ConfigDir         string
	NoTUI             bool
	FastStream        bool
	Strict            bool
	LogLevel          string
	Stdin             io.Reader
	LogWriter         io.Writer
	UpstreamTLSConfig *tls.Config // Optional override for testing.
	SystemRootsPEM    []byte      // Optional override for testing.
	OnListen          func(addr string)
}

type preparedRuntime struct {
	srv       *proxy.Server
	st        *store.Store
	whSched   *webhook.Scheduler
	chaosEng  *chaos.Engine
	stateReg  *state.Registry
	reRecord  *proxy.ReRecordController
	boundAddr net.Addr
	root      *ca.RootCA
}

// RunProxy starts a standalone MockForge proxy in the configured mode and serves until ctx is canceled.
func RunProxy(ctx context.Context, opts ProxyOptions) error {
	if err := opts.Config.Validate(); err != nil {
		return err
	}

	logOut := resolveLogWriter(opts.LogWriter, nil)
	useTUI := !opts.NoTUI && tui.IsInteractiveTTY(logOut)

	var bus *tui.EventBus
	var sink proxy.EventSink
	if useTUI {
		bus = tui.NewEventBus(tui.DefaultEventBusCapacity)
		sink = bus
	} else {
		sink = newConsoleSink(logOut, opts.LogLevel)
	}

	watchCtx, cancelWatch := context.WithCancel(ctx)
	defer cancelWatch()

	rt, err := prepareProxy(
		watchCtx,
		opts.Config,
		opts.ConfigPath,
		opts.ConfigDir,
		opts.FastStream,
		opts.Strict,
		opts.SystemRootsPEM,
		opts.UpstreamTLSConfig,
		sink,
		logOut,
	)
	if err != nil {
		return err
	}

	if opts.OnListen != nil {
		opts.OnListen(rt.boundAddr.String())
	}
	if !useTUI {
		fmt.Fprintf(logOut, "mockforge %s listening on %s\n", opts.Config.Mode, rt.boundAddr.String())
	}

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- rt.srv.Serve(watchCtx)
	}()

	var tuiErrCh chan error
	if useTUI {
		tuiErrCh = make(chan error, 1)
		go func() {
			err := tui.Run(watchCtx, tui.Options{
				Mode:       string(opts.Config.Mode),
				ListenAddr: rt.boundAddr.String(),
				EventBus:   bus,
				Chaos:      rt.chaosEng,
				State:      rt.stateReg,
				ReRecord:   rt.reRecord,
			}, opts.Stdin, logOut)
			cancelWatch()
			tuiErrCh <- err
		}()
	}

	<-watchCtx.Done()

	shutErr := shutdownProxy(rt.srv)
	serveErr := <-serveErrCh
	var tuiErr error
	if tuiErrCh != nil {
		tuiErr = <-tuiErrCh
	}
	whErr := shutdownWebhooks(rt.whSched)
	closeErr := rt.st.Close()
	if serveErr != nil && !errors.Is(serveErr, net.ErrClosed) {
		return serveErr
	}
	if tuiErr != nil && !errors.Is(tuiErr, context.Canceled) {
		return tuiErr
	}
	if shutErr != nil {
		return shutErr
	}
	if whErr != nil {
		return whErr
	}
	return closeErr
}

// RunWrap orchestrates config/CA validation, proxy binding, scoped child execution,
// and bounded graceful shutdown, returning the child's exit code.
func RunWrap(ctx context.Context, opts WrapOptions) (int, error) {
	if len(opts.ChildArgs) == 0 {
		return 1, errors.New("wrap requires a child command")
	}

	logOut := resolveLogWriter(opts.LogWriter, opts.Stderr)
	tuiOut := resolveLogWriter(opts.Stdout, logOut)
	useTUI := !opts.NoTUI && tui.IsInteractiveTTY(tuiOut)

	var (
		bus       *tui.EventBus
		logBuf    *tui.LogBuffer
		sink      proxy.EventSink
		childOut  io.Writer = opts.Stdout
		childErrW io.Writer = opts.Stderr
		proxyLogW io.Writer = logOut
	)
	if useTUI {
		bus = tui.NewEventBus(tui.DefaultEventBusCapacity)
		logBuf = tui.NewLogBuffer(tui.DefaultEventBusCapacity)
		sink = bus
		childOut = logBuf
		childErrW = logBuf
		proxyLogW = logBuf
	} else {
		sink = newConsoleSink(logOut, opts.LogLevel)
	}

	serveCtx, cancelServe := context.WithCancel(context.Background())
	defer cancelServe()

	rt, err := prepareProxy(
		serveCtx,
		opts.Config,
		opts.ConfigPath,
		opts.ConfigDir,
		opts.FastStream,
		false,
		opts.SystemRootsPEM,
		opts.UpstreamTLSConfig,
		sink,
		proxyLogW,
	)
	if err != nil {
		return 1, err
	}

	baseEnv := opts.BaseEnv
	if baseEnv == nil {
		baseEnv = os.Environ()
	}
	childEnv, err := ca.WrappedEnvWithOptions(baseEnv, rt.root, rt.boundAddr.String(), ca.WrapEnvOptions{
		SkipLoopbackNoProxy: opts.SkipLoopbackNoProxy,
	})
	if err != nil {
		_ = closeListenerServer(rt.srv)
		_ = shutdownWebhooks(rt.whSched)
		_ = rt.st.Close()
		return 1, fmt.Errorf("build wrapped environment: %w", err)
	}

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- rt.srv.Serve(serveCtx)
	}()

	childCtx, cancelChild := context.WithCancel(ctx)
	defer cancelChild()

	var tuiErrCh chan error
	if useTUI {
		tuiErrCh = make(chan error, 1)
		go func() {
			err := tui.Run(serveCtx, tui.Options{
				Mode:       string(opts.Config.Mode),
				ListenAddr: rt.boundAddr.String(),
				EventBus:   bus,
				LogBuffer:  logBuf,
				Chaos:      rt.chaosEng,
				State:      rt.stateReg,
				ReRecord:   rt.reRecord,
			}, opts.Stdin, tuiOut)
			cancelChild()
			cancelServe()
			tuiErrCh <- err
		}()
	}

	childCode, childErr := RunChild(childCtx, ChildSpec{
		Args:   opts.ChildArgs,
		Env:    childEnv,
		Dir:    opts.WorkDir,
		Stdin:  opts.Stdin,
		Stdout: childOut,
		Stderr: childErrW,
	})

	cancelServe()
	shutErr := shutdownProxy(rt.srv)
	serveErr := <-serveErrCh
	if tuiErrCh != nil {
		<-tuiErrCh
	}
	whErr := shutdownWebhooks(rt.whSched)
	closeErr := rt.st.Close()

	if serveErr != nil && !errors.Is(serveErr, net.ErrClosed) {
		if childErr == nil {
			childErr = serveErr
		}
	}
	if shutErr != nil && childErr == nil {
		childErr = shutErr
	}
	if whErr != nil && childErr == nil {
		childErr = whErr
	}
	if closeErr != nil && childErr == nil {
		childErr = closeErr
	}

	if childErr != nil && childCode == 0 {
		childCode = 1
	}
	return childCode, childErr
}

func resolveLogWriter(primary, fallback io.Writer) io.Writer {
	if primary != nil {
		return primary
	}
	if fallback != nil {
		return fallback
	}
	return io.Discard
}

func prepareProxy(
	ctx context.Context,
	cfg config.Config,
	configPath string,
	configDir string,
	fastStream bool,
	strict bool,
	systemRootsPEM []byte,
	upstreamTLS *tls.Config,
	sink proxy.EventSink,
	logOut io.Writer,
) (*preparedRuntime, error) {
	root, err := ca.LoadRootCA(configDir)
	if err != nil {
		return nil, fmt.Errorf("Root CA not ready (%w); run `mockforge init` first", err)
	}
	if _, _, err := ca.EnsureBundle(root, systemRootsPEM); err != nil {
		return nil, fmt.Errorf("refresh merged CA bundle: %w", err)
	}

	minter, err := ca.NewLeafMinter(root, ca.LeafMinterOptions{})
	if err != nil {
		return nil, fmt.Errorf("initialize leaf cert minter: %w", err)
	}

	st, err := store.Open(store.Options{
		Dir:             cfg.Storage.Dir,
		Format:          cfg.Storage.Format,
		MaxCaptureBytes: cfg.Storage.MaxCaptureBytes,
	})
	if err != nil {
		return nil, fmt.Errorf("initialize cassette store: %w", err)
	}
	synth.NewInferrer(st).Attach(st)

	canon := matcher.NewFromConfig(cfg.Matching)
	scrubber := redact.New()

	var stateReg *state.Registry
	if len(cfg.State.Resources) > 0 {
		stateReg = state.NewRegistry(cfg.State.Resources)
	}

	var whSched *webhook.Scheduler
	if cfg.Webhooks.TargetBaseURL != "" && len(cfg.Webhooks.Rules) > 0 {
		whSched = webhook.NewScheduler(ctx, webhook.Options{
			TargetBaseURL: cfg.Webhooks.TargetBaseURL,
			Secrets:       cfg.Webhooks.Secrets,
			Rules:         convertWebhookRules(cfg.Webhooks.Rules),
			EventSink:     sink,
		})
	}

	chaosEng := chaos.NewEngine(cfg.Chaos.Rules)
	if cfg.Chaos.HotReload && configPath != "" {
		go chaosEng.WatchFile(ctx, configPath, 200*time.Millisecond, func(msg string) {
			fmt.Fprintln(logOut, msg)
		})
	}

	var synthesizer proxy.ResponseSynthesizer
	if cfg.Synthesis.Enabled {
		llmCli, err := synth.NewHTTPClient(synth.ClientOptions{
			Provider: cfg.Synthesis.Provider,
			Model:    cfg.Synthesis.Model,
			Scrubber: scrubber,
		})
		if err != nil {
			_ = shutdownWebhooks(whSched)
			_ = st.Close()
			return nil, fmt.Errorf("initialize synthesis client: %w", err)
		}
		synthesizer, err = synth.NewSynthesizer(synth.SynthesizerOptions{
			Client:           llmCli,
			Store:            st,
			Scrubber:         scrubber,
			MaxRepairRetries: cfg.Synthesis.MaxRepairRetries,
		})
		if err != nil {
			_ = shutdownWebhooks(whSched)
			_ = st.Close()
			return nil, fmt.Errorf("initialize synthesizer: %w", err)
		}
	}

	reRecord := proxy.NewReRecordController()
	interceptor := proxy.NewRecordReplayInterceptor(proxy.PipelineOptions{
		Mode:                 cfg.Mode,
		FastStream:           fastStream,
		Strict:               strict,
		OfflineSynthFallback: cfg.Synthesis.OfflineFallback,
		Canonicalizer:        canon,
		Scrubber:             scrubber,
		Store:                st,
		State:                stateReg,
		Webhooks:             whSched,
		Chaos:                chaosEng,
		Synthesizer:          synthesizer,
		ReRecord:             reRecord,
		EventSink:            sink,
	})

	srv, err := proxy.NewServer(proxy.Options{
		ListenAddr:        cfg.Proxy.Listen,
		Allowlist:         cfg.Proxy.Allowlist,
		CertManager:       minter,
		UpstreamTLSConfig: upstreamTLS,
		EventSink:         sink,
		Interceptor:       interceptor,
	})
	if err != nil {
		_ = shutdownWebhooks(whSched)
		_ = st.Close()
		return nil, fmt.Errorf("create proxy server: %w", err)
	}

	boundAddr, err := srv.Listen()
	if err != nil {
		_ = shutdownWebhooks(whSched)
		_ = st.Close()
		return nil, fmt.Errorf("%w (try passing --port <free_port>)", err)
	}
	return &preparedRuntime{
		srv:       srv,
		st:        st,
		whSched:   whSched,
		chaosEng:  chaosEng,
		stateReg:  stateReg,
		reRecord:  reRecord,
		boundAddr: boundAddr,
		root:      root,
	}, nil
}

func convertWebhookRules(in []config.WebhookRule) []webhook.EventRule {
	out := make([]webhook.EventRule, 0, len(in))
	for _, r := range in {
		out = append(out, webhook.EventRule{
			Event:            r.Event,
			Provider:         r.Provider,
			Path:             r.Path,
			HeaderName:       r.HeaderName,
			DelayMS:          r.DelayMS,
			JitterMS:         r.JitterMS,
			Duplicate:        r.Duplicate,
			DuplicateCount:   r.DuplicateCount,
			DuplicateDelayMS: r.DuplicateDelayMS,
		})
	}
	return out
}

func shutdownWebhooks(wh *webhook.Scheduler) error {
	if wh == nil {
		return nil
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), defaultShutdownTimeout)
	defer cancel()
	return wh.Shutdown(shutCtx)
}

func shutdownProxy(srv *proxy.Server) error {
	shutCtx, shutCancel := context.WithTimeout(context.Background(), defaultShutdownTimeout)
	defer shutCancel()
	return srv.Shutdown(shutCtx)
}

func closeListenerServer(srv *proxy.Server) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return srv.Shutdown(ctx)
}
