package doctor

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/config"
)

// Status represents the outcome of a single diagnostic check.
type Status string

const (
	StatusPass Status = "PASS"
	StatusWarn Status = "WARN"
	StatusFail Status = "FAIL"
)

const (
	caExpiryWarnWindow = 30 * 24 * time.Hour
	minSystemRootCount = 10
)

// CheckResult describes a single diagnostic probe result.
type CheckResult struct {
	ID          string `json:"id"`
	Target      string `json:"target"`
	Status      Status `json:"status"`
	Message     string `json:"message"`
	Remediation string `json:"remediation,omitempty"`
}

// Report aggregates all diagnostic check results.
type Report struct {
	Checks  []CheckResult `json:"checks"`
	Passed  int           `json:"passed"`
	Warned  int           `json:"warned"`
	Failed  int           `json:"failed"`
	Healthy bool          `json:"healthy"`
}

// Options configures diagnostic check inputs.
type Options struct {
	ConfigPath     string
	ExplicitConfig bool
	ConfigDir      string
	ModeOverride   string
	PortOverride   int
	LookupEnv      func(string) (string, bool)
	GOOS           string
	Now            func() time.Time
}

// Run executes checks DOC-01 through DOC-07 and returns a structured Report.
func Run(opts Options) Report {
	lookupEnv := opts.LookupEnv
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	var checks []CheckResult

	root, doc01 := checkRootCA(opts.ConfigDir, nowFn())
	checks = append(checks, doc01)
	checks = append(checks, checkKeyPermissions(opts.ConfigDir, root, goos))
	checks = append(checks, checkMergedBundle(root))

	cfg, doc04 := checkProjectConfig(opts)
	checks = append(checks, doc04)
	checks = append(checks, checkPortBind(cfg.Proxy.Listen))
	checks = append(checks, checkShellEnvConflicts(lookupEnv))
	checks = append(checks, checkPlatformAdvisories(goos))

	var rep Report
	rep.Checks = checks
	for _, c := range checks {
		switch c.Status {
		case StatusPass:
			rep.Passed++
		case StatusWarn:
			rep.Warned++
		case StatusFail:
			rep.Failed++
		}
	}
	rep.Healthy = rep.Failed == 0
	return rep
}

func checkRootCA(configDir string, now time.Time) (*ca.RootCA, CheckResult) {
	root, err := ca.LoadRootCA(configDir)
	if err != nil {
		return nil, CheckResult{
			ID:          "DOC-01",
			Target:      "Root CA Files",
			Status:      StatusFail,
			Message:     err.Error(),
			Remediation: "Run `mockforge init` (or `mockforge init --force` to replace corrupted/expired CA material).",
		}
	}

	remaining := root.Cert.NotAfter.Sub(now.UTC())
	if remaining <= 0 {
		return root, CheckResult{
			ID:          "DOC-01",
			Target:      "Root CA Files",
			Status:      StatusFail,
			Message:     fmt.Sprintf("Root CA at %s expired on %s", root.CertPath, root.Cert.NotAfter.Format(time.RFC3339)),
			Remediation: "Run `mockforge init --force` to regenerate the expired Root CA.",
		}
	}
	if remaining <= caExpiryWarnWindow {
		return root, CheckResult{
			ID:          "DOC-01",
			Target:      "Root CA Files",
			Status:      StatusWarn,
			Message:     fmt.Sprintf("Root CA at %s expires within 30 days (%s)", root.CertPath, root.Cert.NotAfter.Format(time.RFC3339)),
			Remediation: "Run `mockforge init --force` to rotate the Root CA.",
		}
	}

	return root, CheckResult{
		ID:      "DOC-01",
		Target:  "Root CA Files",
		Status:  StatusPass,
		Message: fmt.Sprintf("Valid ECDSA Root CA at %s (SHA-256: %s)", root.CertPath, root.FingerprintSHA256[:12]),
	}
}

func checkKeyPermissions(configDir string, root *ca.RootCA, goos string) CheckResult {
	var keyPath string
	if root != nil {
		keyPath = root.KeyPath
	} else {
		dir, err := ca.ResolveConfigDir(configDir)
		if err != nil {
			return CheckResult{
				ID:          "DOC-02",
				Target:      "Key Permissions",
				Status:      StatusFail,
				Message:     err.Error(),
				Remediation: "Run `mockforge init` to generate ca.key.",
			}
		}
		keyPath = filepath.Join(dir, "ca.key")
	}

	info, err := os.Stat(keyPath)
	if err != nil {
		return CheckResult{
			ID:          "DOC-02",
			Target:      "Key Permissions",
			Status:      StatusFail,
			Message:     fmt.Sprintf("ca.key not accessible at %s: %v", keyPath, err),
			Remediation: "Run `mockforge init` to create ca.key with restricted permissions.",
		}
	}

	if goos == "windows" {
		return CheckResult{
			ID:      "DOC-02",
			Target:  "Key Permissions",
			Status:  StatusPass,
			Message: fmt.Sprintf("ca.key present at %s (verify owner-only ACL in Properties if shared machine)", keyPath),
		}
	}

	perm := info.Mode().Perm()
	if perm != 0o600 {
		return CheckResult{
			ID:          "DOC-02",
			Target:      "Key Permissions",
			Status:      StatusFail,
			Message:     fmt.Sprintf("ca.key at %s has permissive mode %04o (expected 0600)", keyPath, perm),
			Remediation: fmt.Sprintf("Run `chmod 0600 %q`", keyPath),
		}
	}

	return CheckResult{
		ID:      "DOC-02",
		Target:  "Key Permissions",
		Status:  StatusPass,
		Message: fmt.Sprintf("ca.key permissions locked to 0600 at %s", keyPath),
	}
}

func checkMergedBundle(root *ca.RootCA) CheckResult {
	if root == nil {
		return CheckResult{
			ID:          "DOC-03",
			Target:      "Merged CA Bundle",
			Status:      StatusFail,
			Message:     "Cannot verify ca-bundle.pem without a valid Root CA",
			Remediation: "Run `mockforge init` to generate Root CA and ca-bundle.pem.",
		}
	}

	fresh, err := ca.IsBundleFresh(root.BundlePath, root.Cert, false)
	if err != nil || !fresh {
		return CheckResult{
			ID:          "DOC-03",
			Target:      "Merged CA Bundle",
			Status:      StatusFail,
			Message:     fmt.Sprintf("Merged CA bundle at %s is missing or stale", root.BundlePath),
			Remediation: "Run `mockforge init` to regenerate ca-bundle.pem.",
		}
	}

	total, err := ca.BundleCertCount(root.BundlePath)
	if err != nil {
		return CheckResult{
			ID:          "DOC-03",
			Target:      "Merged CA Bundle",
			Status:      StatusFail,
			Message:     fmt.Sprintf("Failed to read ca-bundle.pem: %v", err),
			Remediation: "Run `mockforge init` to regenerate ca-bundle.pem.",
		}
	}
	sysRoots := total - 1
	if sysRoots < minSystemRootCount {
		return CheckResult{
			ID:          "DOC-03",
			Target:      "Merged CA Bundle",
			Status:      StatusWarn,
			Message:     fmt.Sprintf("Merged CA bundle contains current Root CA but only %d system roots (expected >= %d)", sysRoots, minSystemRootCount),
			Remediation: "Check system CA bundle availability if passthrough HTTPS calls fail in Python or curl.",
		}
	}

	return CheckResult{
		ID:      "DOC-03",
		Target:  "Merged CA Bundle",
		Status:  StatusPass,
		Message: fmt.Sprintf("Merged CA bundle up to date at %s (%d system roots + local CA)", root.BundlePath, sysRoots),
	}
}

func checkProjectConfig(opts Options) (config.Config, CheckResult) {
	cfgPath := opts.ConfigPath
	if cfgPath == "" {
		cfgPath = "mockforge.yaml"
	}

	cfg, found, err := config.LoadOrDefault(cfgPath, opts.ExplicitConfig)
	if err != nil {
		return config.Default(), CheckResult{
			ID:          "DOC-04",
			Target:      "Project Config",
			Status:      StatusFail,
			Message:     err.Error(),
			Remediation: fmt.Sprintf("Fix syntax or invalid fields in %s.", cfgPath),
		}
	}

	if err := cfg.ApplyOverrides(opts.ModeOverride, opts.PortOverride); err != nil {
		return cfg, CheckResult{
			ID:          "DOC-04",
			Target:      "Project Config",
			Status:      StatusFail,
			Message:     err.Error(),
			Remediation: "Pass a valid --mode (auto|record|replay) and --port (1..65535).",
		}
	}

	if !found {
		return cfg, CheckResult{
			ID:          "DOC-04",
			Target:      "Project Config",
			Status:      StatusWarn,
			Message:     fmt.Sprintf("No %s found in working directory; using defaults with empty allowlist (passthrough-all)", cfgPath),
			Remediation: "Run `mockforge init` to create a starter mockforge.yaml.",
		}
	}

	return cfg, CheckResult{
		ID:      "DOC-04",
		Target:  "Project Config",
		Status:  StatusPass,
		Message: fmt.Sprintf("Loaded %s (mode=%s, listen=%s, allowlist=%d hosts)", cfgPath, cfg.Mode, cfg.Proxy.Listen, len(cfg.Proxy.Allowlist)),
	}
}

func checkPortBind(listenAddr string) CheckResult {
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return CheckResult{
			ID:          "DOC-05",
			Target:      "Proxy Port Bind",
			Status:      StatusFail,
			Message:     fmt.Sprintf("Cannot bind proxy listener on %s: %v", listenAddr, err),
			Remediation: "Free the occupied port or pass `--port <free_port>`.",
		}
	}
	_ = ln.Close()

	return CheckResult{
		ID:      "DOC-05",
		Target:  "Proxy Port Bind",
		Status:  StatusPass,
		Message: fmt.Sprintf("Proxy listen address %s is available", listenAddr),
	}
}

func checkShellEnvConflicts(lookupEnv func(string) (string, bool)) CheckResult {
	vars := []string{
		"HTTPS_PROXY", "https_proxy",
		"HTTP_PROXY", "http_proxy",
		"SSL_CERT_FILE", "REQUESTS_CA_BUNDLE", "NODE_EXTRA_CA_CERTS",
	}
	var setVars []string
	for _, k := range vars {
		if v, ok := lookupEnv(k); ok && strings.TrimSpace(v) != "" {
			setVars = append(setVars, k)
		}
	}
	if len(setVars) > 0 {
		return CheckResult{
			ID:          "DOC-06",
			Target:      "Shell Env Conflict",
			Status:      StatusWarn,
			Message:     fmt.Sprintf("Outer shell already defines proxy/CA variables: %s", strings.Join(setVars, ", ")),
			Remediation: "Unset global proxy/CA variables outside `mockforge wrap` to avoid interfering with other tools.",
		}
	}

	return CheckResult{
		ID:      "DOC-06",
		Target:  "Shell Env Conflict",
		Status:  StatusPass,
		Message: "No conflicting proxy or CA variables in current shell",
	}
}

func checkPlatformAdvisories(goos string) CheckResult {
	if goos == "darwin" {
		return CheckResult{
			ID:          "DOC-07",
			Target:      "Platform Advisories",
			Status:      StatusWarn,
			Message:     "macOS detected: Go client binaries query Security.framework and ignore SSL_CERT_FILE",
			Remediation: "Node.js, Python, and curl honor scoped env vars cleanly; see docs/troubleshooting.md for Go child apps on macOS.",
		}
	}
	return CheckResult{
		ID:      "DOC-07",
		Target:  "Platform Advisories",
		Status:  StatusPass,
		Message: fmt.Sprintf("Platform %s supports scoped proxy and CA env vars", goos),
	}
}

// FormatText writes a human-readable diagnostic summary to w.
func FormatText(w io.Writer, rep Report) error {
	for _, c := range rep.Checks {
		if _, err := fmt.Fprintf(w, "[%s] %s (%s): %s\n", c.Status, c.ID, c.Target, c.Message); err != nil {
			return err
		}
		if c.Remediation != "" && c.Status != StatusPass {
			if _, err := fmt.Fprintf(w, "       Fix: %s\n", c.Remediation); err != nil {
				return err
			}
		}
	}
	_, err := fmt.Fprintf(w, "\nSummary: %d passed, %d warned, %d failed\n", rep.Passed, rep.Warned, rep.Failed)
	return err
}

// FormatJSON writes the diagnostic report as indented JSON to w.
func FormatJSON(w io.Writer, rep Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}
