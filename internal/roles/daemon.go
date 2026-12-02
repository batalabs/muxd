// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

// Package roles runs the Hub, worker, and sign-in roles of the muxd executable.
package roles

import (
	"context"
	"crypto/tls"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/agent"
	"github.com/batalabs/muxd/internal/checkpoint"
	"github.com/batalabs/muxd/internal/cliui"
	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/hub"
	"github.com/batalabs/muxd/internal/netutil"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/repomap"
	"github.com/batalabs/muxd/internal/store"
	"github.com/batalabs/muxd/internal/tools"
)

// runWorker runs a worker until ctx ends. With local set it registers with
// the built-in Hub; with paired set it registers with a shared Hub; with
// neither, only terminals on this computer can reach it.
func runWorker(ctx context.Context, version string, local *localHub, paired *workerEnrollment) error {
	unlock, err := lockRole("daemon")
	if err != nil {
		return err
	}
	defer unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	logger := config.NewLogger()
	defer logger.Close()

	prefs := config.LoadPreferences()
	var workspace string
	if paired != nil {
		cwd := paired.workspace
		if cwd == "" {
			cwd = os.Getenv("MUXD_WORKER_WORKSPACE")
		}
		if cwd == "" {
			cwd, err = os.Getwd()
		} else {
			cwd, err = filepath.Abs(cwd)
		}
		if err != nil {
			return fmt.Errorf("locating worker workspace: %w", err)
		}
		workspace, err = filepath.EvalSymlinks(cwd)
		if err != nil {
			return fmt.Errorf("resolving worker workspace: %w", err)
		}
		if info, err := os.Stat(workspace); err != nil || !info.IsDir() {
			return fmt.Errorf("worker workspace must be an existing directory")
		}
	}
	if local != nil || paired != nil {
		prefs.DaemonBindAddress = "127.0.0.1"
	}
	// A worker whose Hub issued it a certificate also serves HTTPS on its
	// approved endpoint's port, so the Hub can reach it without a proxy.
	var hubCert *workerCert
	var hubTLSAddr string
	if paired != nil && paired.Endpoint != "" {
		if hubCert, err = loadWorkerCert(); err != nil {
			return err
		}
		if hubCert != nil {
			if hubTLSAddr, err = workerTLSListen(paired.Endpoint); err != nil {
				return err
			}
		}
	}

	provider.SetOllamaBaseURL(prefs.OllamaURL)
	provider.SetZAICodingPlan(prefs.ZAICodingPlan)

	modelLabel := prefs.Model
	var modelID, apiKey string
	var prov provider.Provider

	if modelLabel != "" {
		providerName, resolvedID := provider.ResolveProviderAndModel(modelLabel, prefs.Provider)
		modelID = resolvedID
		apiKey, _ = config.LoadProviderAPIKey(prefs, providerName)
		if p, err := provider.GetProvider(providerName); err == nil {
			prov = p
		}
	}

	// Apply reasoning preferences to the resolved provider so persisted
	// settings (thinking_budget, reasoning_effort) take effect on startup.
	if ap, ok := prov.(*provider.AnthropicProvider); ok && prefs.ThinkingBudget > 0 {
		ap.SetThinkingBudget(prefs.ThinkingBudget)
	}
	if op, ok := prov.(*provider.OpenAIProvider); ok && prefs.ReasoningEffort != "" {
		op.SetReasoningEffort(prefs.ReasoningEffort)
	}

	provider.SetPricingMap(config.LoadPricing())

	st, err := store.OpenStore()
	if err != nil {
		return fmt.Errorf("opening database: %w", err)
	}
	defer func() { _ = st.Close() }()

	customToolRegistry := tools.NewCustomToolRegistry()
	if ctDir, err := tools.CustomToolsDir(); err == nil {
		loadCustomTools(customToolRegistry, ctDir, logger.Printf)
	}

	bindAddr := prefs.DaemonBindAddress
	if bindAddr == "" {
		bindAddr = "localhost"
	}

	srv := daemon.NewServer(st, apiKey, modelID, modelLabel, prov, &prefs)
	if paired != nil {
		hosted, err := hub.NewHostedProvider(paired.Origin, paired.ID, paired.Credential)
		if err != nil {
			return err
		}
		srv.SetHostedProvider(hosted, hosted.CloseHostedExecution)
		srv.SetPairedWorkspace(workspace)
	}
	srv.SetAgentFactory(func(k, mID, mL string, s *store.Store, sess *domain.Session, p provider.Provider) *agent.Service {
		runner := agent.NewService(k, mID, mL, s, sess, p)
		runner.Cwd = workspace
		return runner
	})
	if local != nil && local.setModelReloader != nil {
		local.setModelReloader(srv.ReloadModel)
		defer local.setModelReloader(nil)
	}
	srv.SetDetectGitRepo(checkpoint.DetectGitRepoIn)
	srv.SetBindAddress(bindAddr)
	srv.SetLogger(logger)
	srv.SetCustomToolRegistry(customToolRegistry)
	srv.SetRepoMapBuilder(func(cwd string) (string, error) {
		rm := repomap.New(cwd, repomap.Config{})
		if err := rm.Build(); err != nil {
			return "", err
		}
		if !rm.HasContent() {
			return "", nil
		}
		return rm.Format(), nil
	})

	if paired != nil && paired.quiet {
		srv.SetQuiet(true)
	} else {
		fmt.Fprintf(os.Stderr, "muxd worker %s starting...\n", version)
	}

	var hubURL, hubCredential, hubName string
	if local != nil {
		hubURL, hubCredential, hubName = local.url, local.credential, "Local"
	}
	if paired != nil {
		hubURL, hubCredential = paired.Origin, paired.Credential
	}
	var registrationDone chan struct{}
	var registrationErr error
	// Hub registration (if configured)
	if hubURL != "" && hubCredential != "" {
		workerToken := hubRegistrationToken(srv, paired != nil)
		hubClient := hub.NewNodeClient(hubURL, hubCredential, workerToken)
		if paired != nil {
			hubClient = hub.NewEnrolledNodeClient(hubURL, hubCredential, workerToken)
			// Only a shared Hub has other workers and member accounts to act
			// for; on the built-in Hub the tools stay hidden.
			discover, dispatch := hubDispatchCallbacks(hubClient)
			srv.SetHubDiscovery(discover)
			srv.SetHubDispatch(dispatch)
		} else {
			srv.SetPushHubMemory(hubClient.PushMemory)
		}

		registrationDone = make(chan struct{})
		go func() {
			defer close(registrationDone)
			select {
			case <-srv.Ready():
			case <-ctx.Done():
				return
			}
			if hubCert != nil {
				stop, err := srv.ServeTLS(hubTLSAddr, &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: hubCert.GetCertificate})
				if err != nil {
					fmt.Fprintf(os.Stderr, "the Hub cannot reach this worker: %v\n", err)
				} else {
					fmt.Fprintf(os.Stderr, "serving HTTPS for the Hub on %s (%s)\n", hubTLSAddr, paired.Endpoint)
					defer func() {
						shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
						defer done()
						_ = stop(shutdown)
					}()
				}
			}
			var identity string
			if paired != nil {
				identity = paired.ID
			} else {
				var err error
				identity, err = nodeInstanceID()
				if err != nil {
					fmt.Fprintf(os.Stderr, "hub registration: %v\n", err)
					return
				}
			}
			port := srv.Port()
			name := hubName
			if name == "" {
				name, _ = os.Hostname()
			}
			regHost := netutil.PickRegistrationHost(bindAddr, hubURL)
			nodeID := ""
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for ctx.Err() == nil {
				info := buildNodeInfo(srv)
				info.InstanceID = identity
				info.Workspace = workspace
				if paired != nil {
					info.Engines = append(info.Engines, "hub-inference")
				}
				if nodeID == "" {
					registered, err := hubClient.Register(name, regHost, port, version, info)
					if err == hub.ErrWorkerAccess {
						registrationErr = err
						cancel()
						return
					}
					if err != nil {
						fmt.Fprintf(os.Stderr, "hub registration failed: %v\n", err)
					} else if paired != nil && registered != paired.ID {
						fmt.Fprintln(os.Stderr, "hub returned a mismatched worker ID")
					} else {
						nodeID = registered
						logger.SetForwarder(func(level, message string) {
							_ = hubClient.IngestLog(registered, level, message)
						})
						if paired.quietStart() {
							t := cliui.New(os.Stderr)
							fmt.Fprintf(os.Stderr, "  %s %s\n", t.Accent.Render("✓"), t.Muted.Render("Worker registered with the Hub, ready for sessions"))
						} else {
							fmt.Fprintf(os.Stderr, "registered with the Hub as worker %s\n", nodeID)
						}
					}
				} else {
					if hubCert != nil && hubCert.needsRenewal(time.Now()) {
						if err := hubCert.renew(func(csr string) (string, error) { return hubClient.RenewCertificate(nodeID, csr) }); err != nil {
							fmt.Fprintf(os.Stderr, "renewing the worker certificate: %v\n", err)
						}
					}
					err := hubClient.Heartbeat(nodeID, info)
					if err == hub.ErrWorkerAccess {
						registrationErr = err
						cancel()
						return
					}
					if hub.IsNodePurgedError(err) {
						nodeID = ""
						logger.SetForwarder(nil)
						continue
					}
				}
				select {
				case <-ctx.Done():
					if nodeID != "" {
						_ = hubClient.MarkOffline(nodeID)
					}
					return
				case <-ticker.C:
				}
			}
		}()
	}

	err = serveRole(ctx, srv.Ready(), func() error { return srv.Start(4096) }, srv.Shutdown, nil)
	cancel()
	if registrationDone != nil {
		<-registrationDone
	}
	if err == nil && registrationErr != nil {
		return registrationErr
	}
	return err
}

func nodeInstanceID() (string, error) {
	dir, err := config.DataDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "node.identity")
	current, err := os.ReadFile(path)
	if err == nil {
		id := strings.TrimSpace(string(current))
		if len(id) == 36 {
			return id, nil
		}
		return "", fmt.Errorf("invalid worker identity file")
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	id := domain.NewUUID()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, writeErr := file.WriteString(id)
	closeErr := file.Close()
	if writeErr != nil {
		_ = os.Remove(path)
		return "", writeErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	return id, nil
}

func buildNodeInfo(srv *daemon.Server) hub.NodeInfo {
	info := srv.NodeInfo()
	caps := hub.NodeInfo{
		Platform: runtime.GOOS,
		Arch:     runtime.GOARCH,
	}
	if v, ok := info["provider"].(string); ok {
		caps.Provider = v
		caps.Engines = []string{"native"}
	}
	if v, ok := info["model"].(string); ok {
		caps.Model = v
	}
	if v, ok := info["tools"].([]string); ok {
		caps.Tools = v
	}
	if v, ok := info["mcp_tools"].([]string); ok {
		caps.MCPTools = v
	}
	return caps
}

// loadCustomTools registers the saved custom tools in dir. Problems go to the
// worker log and never stop the worker from starting.
func loadCustomTools(reg *tools.CustomToolRegistry, dir string, logf func(string, ...any)) {
	warnings, err := reg.LoadFromDir(dir)
	if err != nil {
		logf("custom tools: %v", err)
	}
	for _, w := range warnings {
		logf("custom tools: %s", w)
	}
}

// hubRegistrationToken is the credential the Hub uses to call this worker. A
// shared Hub gets its own token, which the worker refuses on its settings and
// pairing routes; the built-in Hub on this computer uses the worker token.
func hubRegistrationToken(srv *daemon.Server, enrolled bool) string {
	if enrolled {
		return srv.EnableHubToken()
	}
	return srv.AuthToken()
}
