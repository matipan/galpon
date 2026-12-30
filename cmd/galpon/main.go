package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/google/uuid"
	"github.com/matipan/galpon/internal/app"
	"github.com/matipan/galpon/internal/config"
	"github.com/matipan/galpon/internal/herdr"
	"github.com/matipan/galpon/internal/herdrapp"
	"github.com/matipan/galpon/internal/model"
	"github.com/matipan/galpon/internal/piagent"
	"github.com/matipan/galpon/internal/screen"
	"github.com/matipan/galpon/internal/store"
	"github.com/matipan/galpon/internal/tui"
	"github.com/muesli/termenv"
	"golang.org/x/term"
)

const version = "0.1.0"

// commit can be set at build time with -ldflags "-X main.commit=...";
// otherwise it is resolved from the VCS information stamped by the Go toolchain.
var commit = ""

func buildCommit() string {
	if commit != "" {
		return commit
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	revision := ""
	modified := false
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	if revision == "" {
		return "unknown"
	}
	if modified {
		return revision + "-dirty"
	}
	return revision
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		var exit exitError
		if errors.As(err, &exit) {
			if exit.message != "" {
				fmt.Fprintln(os.Stderr, "galpon:", exit.message)
			}
			os.Exit(exit.code)
		}
		fmt.Fprintln(os.Stderr, "galpon:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if routed, err := screenRoute(cfg, args); routed {
		return err
	}
	if len(args) == 0 {
		return runTUI(cfg)
	}
	switch args[0] {
	case "connect":
		return connectCommand(cfg, args[1:])
	case "status":
		return statusCommand(cfg, args[1:])
	case "disconnect":
		return disconnectCommand(args[1:])
	case "screen":
		return screenCommand(cfg, args[1:])
	case "serve":
		return serve(cfg)
	case "companion":
		return companionCommand(cfg, args[1:])
	case "factory":
		return factoryCommand(cfg, args[1:])
	case "daemon":
		return daemonCommand(cfg, args[1:])
	case "communication":
		return communicationCommand(cfg, args[1:])
	case "repo":
		return repoCommand(cfg, args[1:])
	case "workspace":
		return workspaceCommand(cfg, args[1:])
	case "worktree":
		return worktreeCommand(cfg, args[1:])
	case "work":
		return workCommand(cfg, args[1:])
	case "operations":
		return operationsCommand(cfg, args[1:])
	case "agent":
		return agentCommand(cfg, args[1:])
	case "cleanup":
		return cleanupCommand(cfg, args[1:])
	case "checkpoint":
		return checkpointCommand(cfg, args[1:])
	case "pi":
		return piCommand(cfg, args[1:])
	case "runtime":
		return runtimeCommand(cfg, args[1:])
	case "review":
		return reviewCommand(cfg, args[1:])
	case "herdr":
		return herdrCommand(cfg, args[1:])
	case "herdr-app":
		return herdrAppCommand(cfg, args[1:])
	case "snapshot":
		return snapshotCommand(cfg, args[1:])
	case "version", "--version", "-v":
		return versionCommand(args[1:])
	case "help", "--help", "-h":
		usage(os.Stdout)
		return nil
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func usage(w io.Writer) {
	_, _ = fmt.Fprint(w, `Galpon — a terminal-first workstation for durable coding agents

Usage:
  galpon                         Open the command center
  galpon daemon start|stop|restart|status
  galpon factory                     Open the autonomous feature-work Factory
  galpon factory start|stop|restart|status
  galpon communication upgrade [--known-todo-links file]
  galpon communication recover-runtime --agent <agent-id> --runtime <runtime-id>
  galpon companion [--listen 127.0.0.1:8420] [--origin URL] [--tailscale-user login]
  galpon repo add <path-or-url> [--title title] [--remote name=url] [--push-remote name]
  galpon repo remote add <repository> <name> <url> [--push-url url] [--push-default]
  galpon repo remote list <repository>
  galpon workspace create <title>
  galpon worktree create --repo <id> (--workspace <id> | --workspace-title <title>) [--remote name] [--ref ref]
  galpon worktree open <id>
  galpon work [--all] [--json] <agent-id-or-title>
  galpon operations [--json] <agent-id-or-title>
  galpon agent create <title> --workspace <id> [--harness pi|claude|codex] [--role role] [--context-agent id]
  galpon agent create <title> --workspace <id> --repo <id>
  galpon agent create <title> --workspace <id> --placement-agent <id> [--share]
  galpon agent create <title> --workspace <id> --cwd <absolute-path>
  galpon agent open <id>
  galpon agent send <id> <message>
  galpon agent show <id>
  galpon agent rename <id> <new name>
  galpon agent worktree add <agent> [--repo id] [--branch name | --detach] [--base ref] [--remote name]
  galpon agent worktree remove <agent> <path-or-id> [--force]
  galpon agent export <agent> <file>  Write one agent's Pi conversation to a file
  galpon agent import <file> --workspace <id> [--title title] [--role role] [placement options]
  galpon cleanup                     Permanently remove soft-deleted state and files
  galpon review setup                Prepare optional offline Neovim Review
  galpon checkpoint create [--passphrase-file path] [--allow-local-remotes] <file>
  galpon checkpoint restore [--passphrase-file path] <file>
  galpon herdr install           Install the Ctrl-K and Ctrl-Alt-N popup bindings
  galpon herdr config            Print the Herdr bindings
  galpon herdr new-agent         Open the direct New Agent popup route (Herdr only)
  galpon herdr fork-agent        Open the fork agent popup for the current Herdr agent (Herdr only)
  galpon herdr new-repository    Open the direct Add Repository popup route (Herdr only)
  galpon herdr operations        Open the direct Operations popup route (Herdr only)
  galpon herdr-app install       Install the Galpon mods, layout and keys in the Herdr app
  galpon herdr-app sounds [barn|default]
                                 Show or select the alert sounds of the Herdr app: the barn sounds or its own
  galpon herdr-app new-agent     Open the New Agent form for the focused Herdr app terminal
  galpon connect <machine> [--host-galpon path]
                                 Make this computer a screen of the Galpon on that herdr-core machine
  galpon status                  Tell where Galpon runs
  galpon disconnect              Make this computer stop being a screen
  galpon version [--json]        Print the version
`)
}

func runTUI(cfg config.Config) error {
	client, err := ensureDaemon(cfg)
	if err != nil {
		return err
	}
	return tui.Run(client, callerRendererAdapter(cfg))
}

func runHerdrTUI(cfg config.Config, target tui.StartupTarget) error {
	client, err := ensureDaemon(cfg)
	if err != nil {
		return err
	}
	dashboard, err := client.Dashboard(context.Background())
	if err != nil {
		return err
	}
	route := tui.StartupRoute{Target: target}
	resolveCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	switch target {
	case tui.StartupNewAgent:
		var agent model.Agent
		route.WorkspaceID, agent, err = herdr.ResolveNewAgentContext(resolveCtx, dashboard)
		route.AgentID = agent.ID
	case tui.StartupForkAgent:
		var agent model.Agent
		agent, route.WorkspaceID, err = herdr.ResolveOperationsAgent(resolveCtx, dashboard)
		route.AgentID = agent.ID
	case tui.StartupNewRepository:
		// Repository creation does not depend on the active pane context.
	case tui.StartupOperations:
		var agent model.Agent
		agent, route.WorkspaceID, err = herdr.ResolveOperationsAgent(resolveCtx, dashboard)
		route.AgentID = agent.ID
	default:
		return fmt.Errorf("invalid Herdr popup route")
	}
	if err != nil {
		return err
	}
	return tui.RunWithStartup(client, herdr.Adapter{Bin: cfg.HerdrBin}, route)
}

func serve(cfg config.Config) error {
	if err := ensurePiPackages(cfg); err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(cfg.StateDir, "daemon.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("galpon is already running")
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) }()
	logFile, err := os.OpenFile(filepath.Join(cfg.StateDir, "galpon.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = logFile.Close() }()
	logger := log.New(logFile, "", log.Ldate|log.Ltime|log.Lmicroseconds)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	application, automaticCommunicationUpgrade, err := app.OpenDaemon(ctx, cfg, logger, herdr.Adapter{Bin: cfg.HerdrBin}, herdrapp.Adapter{Logger: logger})
	if err != nil {
		return err
	}
	defer func() { _ = application.Close() }()
	if err := os.WriteFile(filepath.Join(cfg.StateDir, "galpon.pid"), []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o600); err != nil {
		return err
	}
	defer func() { _ = os.Remove(filepath.Join(cfg.StateDir, "galpon.pid")) }()
	defer func() { _ = os.Remove(cfg.Socket) }()
	server := app.NewServer(application)
	upgradeFailure := make(chan error, 1)
	if automaticCommunicationUpgrade {
		go func() {
			select {
			case <-server.Ready():
				if err := runAutomaticCommunicationUpgrade(ctx, application, logger); err != nil && ctx.Err() == nil {
					upgradeFailure <- err
					cancel()
				}
			case <-ctx.Done():
			}
		}()
	}
	go func() {
		<-ctx.Done()
		shutdownClient := app.NewClient(cfg.Socket)
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer stopCancel()
		_ = shutdownClient.Shutdown(stopCtx)
	}()
	logger.Printf("Galpon %s listening on %s", version, cfg.Socket)
	serveErr := server.Serve(cfg.Socket)
	select {
	case err := <-upgradeFailure:
		return fmt.Errorf("automatic communication upgrade stopped safely: %w", err)
	default:
		return serveErr
	}
}

func runAutomaticCommunicationUpgrade(ctx context.Context, application *app.App, logger *log.Logger) error {
	// The daemon selects the installed generation. Hard-coding the previous
	// generation here leaves an ordinary reinstall stuck in maintenance.
	result, err := application.UpgradeCommunicationV2(ctx, app.CommunicationUpgradeRequest{
		IdleTimeout: 5 * time.Minute, BarrierTimeout: 5 * time.Minute,
	})
	if err != nil {
		logger.Printf("automatic communication upgrade stopped safely: %v", err)
		return err
	}
	logger.Printf("automatic communication upgrade complete: generation=%d messages=%d operations=%d results=%d receipts=%d joins=%d todo_links=%d ready_agents=%d backup_verified=%t", result.Generation, result.Messages, result.Operations, result.Results, result.Receipts, result.Joins, result.TodoLinks, result.ReadyAgents, result.BackupVerified)
	return nil
}

func companionCommand(cfg config.Config, args []string) error {
	flags := flag.NewFlagSet("companion", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	listen := flags.String("listen", "127.0.0.1:8420", "loopback listen address")
	origin := flags.String("origin", "", "exact allowed browser origin")
	tailscaleUser := flags.String("tailscale-user", "", "exact Tailscale login required through Serve")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("usage: galpon companion [--listen 127.0.0.1:8420] [--origin URL] [--tailscale-user login]")
	}
	listenAddress := strings.TrimSpace(*listen)
	host, _, err := net.SplitHostPort(listenAddress)
	if err != nil || host != "127.0.0.1" {
		return fmt.Errorf("companion --listen must use 127.0.0.1:PORT")
	}
	allowedOrigin := strings.TrimSpace(*origin)
	if allowedOrigin == "" {
		allowedOrigin = "http://" + listenAddress
	}
	originURL, err := url.ParseRequestURI(allowedOrigin)
	if err != nil || (originURL.Scheme != "http" && originURL.Scheme != "https") || originURL.Host == "" || originURL.Path != "" || originURL.RawQuery != "" || originURL.Fragment != "" || originURL.User != nil {
		return fmt.Errorf("companion --origin must be an exact HTTP or HTTPS origin")
	}
	scheme := strings.ToLower(originURL.Scheme)
	hostname := strings.ToLower(originURL.Hostname())
	originHost := hostname
	if port := originURL.Port(); port != "" && (scheme != "http" || port != "80") && (scheme != "https" || port != "443") {
		originHost = net.JoinHostPort(hostname, port)
	}
	allowedOrigin = scheme + "://" + originHost
	expectedTailscaleUser := strings.TrimSpace(*tailscaleUser)
	if scheme == "http" && allowedOrigin != "http://"+listenAddress {
		return fmt.Errorf("companion HTTP origin must be the exact loopback listener; use HTTPS for Tailscale Serve")
	}
	if hostname != "127.0.0.1" && expectedTailscaleUser == "" {
		return fmt.Errorf("companion --tailscale-user is required for a non-loopback origin")
	}
	client, err := ensureDaemon(cfg)
	if err != nil {
		return err
	}
	companionStore, err := store.Open(cfg.StateDir)
	if err != nil {
		return err
	}
	defer func() { _ = companionStore.Close() }()
	companionLog, err := os.OpenFile(filepath.Join(cfg.StateDir, "companion.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = companionLog.Close() }()
	server := app.NewCompanionServer(companionStore, client, allowedOrigin)
	server.Palette = tui.CompanionPalette()
	server.Logger = log.New(companionLog, "", log.Ldate|log.Ltime|log.Lmicroseconds)
	server.TailscaleUser = expectedTailscaleUser
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() {
		<-ctx.Done()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutdownCancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	localURL := "http://" + listenAddress
	fmt.Printf("Galpon companion listening at %s\n", localURL)
	if allowedOrigin != localURL {
		fmt.Printf("Allowed browser origin: %s\n", allowedOrigin)
	}
	return server.Serve(listenAddress)
}

func ensureDaemon(cfg config.Config) (*app.Client, error) {
	client := screenClient(setCallerRenderer(app.NewClient(cfg.Socket)))
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	err := client.Health(ctx)
	cancel()
	if err == nil {
		return client, nil
	}
	if screen.Active() {
		err := startDaemonInCore()
		if err == nil {
			return client, nil
		}
		if !errors.Is(err, herdrapp.ErrCore) {
			return nil, err
		}
		fmt.Fprintf(os.Stderr, "galpon: %v; the daemon starts with the environment of this SSH login\n", err)
	}
	if err := ensurePiPackages(cfg); err != nil {
		return nil, err
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(filepath.Join(cfg.StateDir, "galpon.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	command := exec.Command(executable, "serve")
	command.Env = daemonEnvironment(os.Environ())
	command.Stdin = nil
	command.Stdout = logFile
	command.Stderr = logFile
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		_ = logFile.Close()
		return nil, err
	}
	_ = command.Process.Release()
	_ = logFile.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		err = client.Health(ctx)
		cancel()
		if err == nil {
			if waitErr := waitForAutomaticCommunicationUpgrade(client, 30*time.Minute); waitErr != nil {
				return nil, waitErr
			}
			return client, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil, fmt.Errorf("daemon did not start; see %s", filepath.Join(cfg.StateDir, "galpon.log"))
}

func waitForAutomaticCommunicationUpgrade(client *app.Client, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	last := app.CommunicationProtocolState{}
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		state, err := client.CommunicationProtocol(ctx)
		cancel()
		if err == nil {
			last = state
			if state.Complete && state.Generation >= 2 && !state.Maintenance {
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("daemon is running, but its automatic communication upgrade did not complete: generation=%d complete=%t maintenance=%t; see the daemon log", last.Generation, last.Complete, last.Maintenance)
}

func ensurePiPackages(cfg config.Config) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	return piagent.EnsureRequiredPackages(ctx, cfg)
}

// daemonEnvironment keeps configuration and provider access, but not the
// identity of an agent whose tool or terminal happened to start this service.
func daemonEnvironment(environment []string) []string {
	filtered := make([]string, 0, len(environment))
	for _, value := range environment {
		key, _, _ := strings.Cut(value, "=")
		switch key {
		case "GALPON_CHECKPOINT_PASSPHRASE", "GALPON_SOCKET", "GALPON_RUNTIME_ID",
			"GALPON_PROTOCOL_GENERATION", "GALPON_PI_EXTENSION", "GALPON_PLACEMENT", "GALPON_FOLDER_INSTRUCTIONS",
			"GALPON_AGENT_ID", "GALPON_AGENT_TITLE", "GALPON_AGENT_ROLE",
			"GALPON_WORKSPACE_ID", "GALPON_WORKSPACE_TITLE", "GALPON_CONSOLE_ACTIVE",
			// The terminal app context belongs to the command that started the
			// daemon, and so does the screen that ran that command.
			"GALPON_RENDERER", "HC_TERMINAL_ID", screen.Variable,
			// With the herdr-core scope of a terminal, the daemon would end
			// when that terminal ends.
			herdrapp.ScopeVariable:
			continue
		}
		filtered = append(filtered, value)
	}
	return filtered
}

func communicationCommand(cfg config.Config, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: galpon communication upgrade [options] | galpon communication recover-runtime --agent <agent-id> --runtime <runtime-id>")
	}
	if args[0] == "recover-runtime" {
		return recoverCommunicationRuntimeCommand(cfg, args[1:])
	}
	if args[0] != "upgrade" {
		return fmt.Errorf("usage: galpon communication upgrade [options] | galpon communication recover-runtime --agent <agent-id> --runtime <runtime-id>")
	}
	flags := flag.NewFlagSet("communication upgrade", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	knownTodoPath := flags.String("known-todo-links", "", "JSON file with known legacy TODO links")
	idleTimeout := flags.Int("idle-timeout", 300, "seconds to wait for safe idle")
	barrierTimeout := flags.Int("barrier-timeout", 300, "seconds to wait for runtime registration")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || *idleTimeout < 1 || *barrierTimeout < 1 {
		return fmt.Errorf("usage: galpon communication upgrade [--known-todo-links file] [--idle-timeout seconds] [--barrier-timeout seconds]")
	}
	links := []map[string]any{}
	if strings.TrimSpace(*knownTodoPath) != "" {
		data, err := os.ReadFile(strings.TrimSpace(*knownTodoPath))
		if err != nil {
			return fmt.Errorf("read known TODO links: %w", err)
		}
		if len(data) > 1<<20 {
			return fmt.Errorf("known TODO link file exceeds 1 MiB")
		}
		if err := json.Unmarshal(data, &links); err != nil {
			return fmt.Errorf("parse known TODO links: %w", err)
		}
	}
	client, err := ensureDaemon(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*idleTimeout+*barrierTimeout+60)*time.Second)
	defer cancel()
	result, err := client.UpgradeCommunicationV2(ctx, map[string]any{
		"knownTodoLinks":     links,
		"idleTimeoutSeconds": *idleTimeout, "barrierTimeoutSeconds": *barrierTimeout,
	})
	if err != nil {
		return fmt.Errorf("communication upgrade stopped safely; maintenance can remain active: %w", err)
	}
	fmt.Printf("Communication protocol generation %d is active. Backup verified. Migrated %d messages, %d operations, %d results, %d receipts, %d joins, and %d TODO links. Registered %d of %d running runtimes. Rebuilt %d ready wakes.\n",
		result.Generation, result.Messages, result.Operations, result.Results, result.Receipts, result.Joins, result.TodoLinks,
		result.RegisteredRuntimes, result.RunningRuntimes, result.ReadyAgents)
	return nil
}

func recoverCommunicationRuntimeCommand(cfg config.Config, args []string) error {
	flags := flag.NewFlagSet("communication recover-runtime", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	agentID := flags.String("agent", "", "exact durable agent ID")
	runtimeID := flags.String("runtime", "", "exact Pi runtime ID")
	if err := flags.Parse(args); err != nil {
		return err
	}
	*agentID = strings.TrimSpace(*agentID)
	*runtimeID = strings.TrimSpace(*runtimeID)
	if flags.NArg() != 0 || *agentID == "" || *runtimeID == "" {
		return fmt.Errorf("usage: galpon communication recover-runtime --agent <agent-id> --runtime <runtime-id>")
	}
	client, err := ensureDaemon(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	result, err := client.RecoverCommunicationRuntime(ctx, *agentID, *runtimeID)
	if err != nil {
		return err
	}
	if result.AlreadyRecovered {
		fmt.Printf("Runtime %s for agent %s was already recovered at communication generation %d.\n", result.RuntimeID, result.AgentID, result.Generation)
		return nil
	}
	fmt.Printf("Recovered runtime %s for agent %s at communication generation %d. Requeued %d deliveries, %d operations, %d receipts, %d TODO links, and %d TODO settlements.\n",
		result.RuntimeID, result.AgentID, result.Generation, result.Deliveries, result.Operations, result.Receipts, result.TodoLinks, result.TodoSettlements)
	return nil
}

func daemonCommand(cfg config.Config, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("daemon needs start, stop, restart, or status")
	}
	client := app.NewClient(cfg.Socket)
	switch args[0] {
	case "start":
		_, err := ensureDaemon(cfg)
		if err == nil {
			fmt.Println("Galpon is running")
		}
		return err
	case "stop":
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if err := client.Shutdown(ctx); err != nil {
			return err
		}
		fmt.Println("Galpon stopped")
		return nil
	case "restart":
		healthCtx, healthCancel := context.WithTimeout(context.Background(), time.Second)
		running := client.Health(healthCtx) == nil
		healthCancel()
		if running {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			// A shutdown that is already in progress drops the request;
			// waiting on the lock below confirms the daemon exits either way.
			_ = client.Shutdown(ctx)
			if err := waitDaemonExit(cfg); err != nil {
				return err
			}
		}
		_, err := ensureDaemon(cfg)
		if err == nil {
			fmt.Println("Galpon restarted")
		}
		return err
	case "status":
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := client.Health(ctx); err != nil {
			fmt.Println("stopped")
			return nil
		}
		fmt.Println("running")
		return nil
	default:
		return fmt.Errorf("unknown daemon command %q", args[0])
	}
}

// waitDaemonExit waits until the stopped daemon releases daemon.lock. Shutdown
// responds before the process exits, so starting immediately would race the old
// daemon for the lock.
func waitDaemonExit(cfg config.Config) error {
	lockPath := filepath.Join(cfg.StateDir, "daemon.lock")
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return err
		}
		flockErr := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if flockErr == nil {
			_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		}
		_ = lock.Close()
		if flockErr == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("daemon did not stop; see %s", filepath.Join(cfg.StateDir, "galpon.log"))
}

func repoCommand(cfg config.Config, args []string) error {
	if len(args) >= 2 && args[0] == "add" {
		fs := flag.NewFlagSet("repo add", flag.ContinueOnError)
		title := fs.String("title", "", "display title")
		pushRemote := fs.String("push-remote", "", "default push remote")
		var values repeatedFlag
		fs.Var(&values, "remote", "additional remote in name=url form; repeatable")
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		remotes := make([]model.RepositoryRemote, 0, len(values))
		for _, value := range values {
			name, remoteURL, ok := strings.Cut(value, "=")
			if !ok {
				return fmt.Errorf("--remote must use name=url")
			}
			remotes = append(remotes, model.RepositoryRemote{Name: name, FetchURL: remoteURL, PushURL: remoteURL})
		}
		client, err := ensureDaemon(cfg)
		if err != nil {
			return err
		}
		value, err := client.AddRepository(context.Background(), app.AddRepositoryRequest{Path: args[1], Title: *title, Remotes: remotes, PushRemote: *pushRemote})
		if err == nil {
			printJSON(value)
		}
		return err
	}
	if len(args) >= 3 && args[0] == "remote" && args[1] == "list" {
		client, err := ensureDaemon(cfg)
		if err != nil {
			return err
		}
		dashboard, err := client.Dashboard(context.Background())
		if err != nil {
			return err
		}
		repo := findRepository(dashboard.Repositories, args[2])
		if repo.ID == "" {
			return fmt.Errorf("repository not found: %s", args[2])
		}
		printJSON(map[string]any{"defaultRemote": repo.DefaultRemote, "pushRemote": repo.PushRemote, "remotes": repo.Remotes})
		return nil
	}
	if len(args) >= 5 && args[0] == "remote" && args[1] == "add" {
		fs := flag.NewFlagSet("repo remote add", flag.ContinueOnError)
		pushURL := fs.String("push-url", "", "separate push URL")
		pushDefault := fs.Bool("push-default", false, "use this remote for plain git push")
		if err := fs.Parse(args[5:]); err != nil {
			return err
		}
		client, err := ensureDaemon(cfg)
		if err != nil {
			return err
		}
		dashboard, err := client.Dashboard(context.Background())
		if err != nil {
			return err
		}
		repo := findRepository(dashboard.Repositories, args[2])
		if repo.ID == "" {
			return fmt.Errorf("repository not found: %s", args[2])
		}
		value, err := client.AddRepositoryRemote(context.Background(), repo.ID, args[3], args[4], *pushURL, *pushDefault)
		if err == nil {
			printJSON(value)
		}
		return err
	}
	return fmt.Errorf("usage: galpon repo add <path-or-url> [--title title] [--remote name=url] [--push-remote name]\n       galpon repo remote add <repository> <name> <url> [--push-url url] [--push-default]\n       galpon repo remote list <repository>")
}

type repeatedFlag []string

func (f *repeatedFlag) String() string { return strings.Join(*f, ",") }
func (f *repeatedFlag) Set(value string) error {
	*f = append(*f, value)
	return nil
}

func findRepository(items []model.Repository, query string) model.Repository {
	for _, repo := range items {
		if repo.ID == query || strings.EqualFold(repo.Title, query) {
			return repo
		}
	}
	return model.Repository{}
}

func findWorkspace(items []model.Workspace, query string) model.Workspace {
	for _, workspace := range items {
		if workspace.ID == query || strings.EqualFold(workspace.Title, query) {
			return workspace
		}
	}
	return model.Workspace{}
}

const agentWorktreeUsage = "usage: galpon agent worktree add <agent> [--repo <repository>] [--branch <name> | --detach] [--base <ref>] [--remote <name>] [--fetch=false]\n       galpon agent worktree remove <agent> <path-or-id> [--force]"

// agentWorktreeCommand adds an extra worktree to an agent folder or removes one.
func agentWorktreeCommand(client *app.Client, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("%s", agentWorktreeUsage)
	}
	dashboard, err := client.Dashboard(context.Background())
	if err != nil {
		return err
	}
	agent := findAgent(dashboard.Agents, args[1])
	if agent.ID == "" {
		return fmt.Errorf("agent not found: %s", args[1])
	}
	switch args[0] {
	case "add":
		fs := flag.NewFlagSet("agent worktree add", flag.ContinueOnError)
		repository := fs.String("repo", "", "repository ID or title; defaults to the repository of the primary worktree")
		branch := fs.String("branch", "", "new or existing branch; an existing remote branch with this name is continued")
		base := fs.String("base", "", "remote branch, reference such as pull/123/head, or commit")
		remote := fs.String("remote", "", "repository remote")
		detach := fs.Bool("detach", false, "check out the base without a branch")
		fetch := fs.Bool("fetch", true, "fetch the remote first")
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return fmt.Errorf("%s", agentWorktreeUsage)
		}
		value, err := client.AddAgentWorktree(context.Background(), agent.ID, app.AddAgentWorktreeRequest{Repository: *repository, Branch: *branch, Base: *base, Remote: *remote, Detach: *detach, NoFetch: !*fetch})
		if err == nil {
			printJSON(value)
		}
		return err
	case "remove":
		if len(args) < 3 {
			return fmt.Errorf("%s", agentWorktreeUsage)
		}
		fs := flag.NewFlagSet("agent worktree remove", flag.ContinueOnError)
		force := fs.Bool("force", false, "discard uncommitted changes")
		if err := fs.Parse(args[3:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return fmt.Errorf("%s", agentWorktreeUsage)
		}
		value, err := client.RemoveAgentWorktree(context.Background(), agent.ID, app.RemoveAgentWorktreeRequest{Worktree: args[2], Force: *force})
		if err == nil {
			printJSON(value)
		}
		return err
	default:
		return fmt.Errorf("%s", agentWorktreeUsage)
	}
}

func findAgent(items []model.Agent, query string) model.Agent {
	for _, agent := range items {
		if agent.ID == query || strings.EqualFold(agent.Title, query) {
			return agent
		}
	}
	return model.Agent{}
}

func workspaceCommand(cfg config.Config, args []string) error {
	if len(args) < 2 || args[0] != "create" {
		return fmt.Errorf("usage: galpon workspace create <title>")
	}
	client, err := ensureDaemon(cfg)
	if err != nil {
		return err
	}
	ws, err := client.CreateWorkspace(context.Background(), app.CreateWorkspaceRequest{Title: args[1]})
	if err == nil {
		printJSON(ws)
	}
	return err
}

func worktreeCommand(cfg config.Config, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("worktree needs create or open")
	}
	client, err := ensureDaemon(cfg)
	if err != nil {
		return err
	}
	switch args[0] {
	case "create":
		fs := flag.NewFlagSet("worktree create", flag.ContinueOnError)
		repositoryQuery := fs.String("repo", "", "repository ID or title")
		workspaceQuery := fs.String("workspace", "", "existing workspace ID or title")
		workspaceTitle := fs.String("workspace-title", "", "title for a new workspace")
		remote := fs.String("remote", "", "source remote")
		ref := fs.String("ref", "", "source reference")
		fetch := fs.Bool("fetch", true, "fetch the source remote first")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return fmt.Errorf("usage: galpon worktree create --repo <id> (--workspace <id> | --workspace-title <title>)")
		}
		dashboard, err := client.Dashboard(context.Background())
		if err != nil {
			return err
		}
		repository := findRepository(dashboard.Repositories, *repositoryQuery)
		if repository.ID == "" {
			return fmt.Errorf("repository not found: %s", *repositoryQuery)
		}
		request := app.CreateWorktreeRequest{RepositoryID: repository.ID, Remote: *remote, Ref: *ref, FetchFirst: *fetch}
		switch {
		case strings.TrimSpace(*workspaceQuery) != "" && strings.TrimSpace(*workspaceTitle) != "":
			return fmt.Errorf("select an existing workspace or provide --workspace-title, not both")
		case strings.TrimSpace(*workspaceQuery) != "":
			workspace := findWorkspace(dashboard.Workspaces, *workspaceQuery)
			if workspace.ID == "" {
				return fmt.Errorf("workspace not found: %s", *workspaceQuery)
			}
			request.WorkspaceID = workspace.ID
		case strings.TrimSpace(*workspaceTitle) != "":
			request.WorkspaceTitle = *workspaceTitle
		default:
			return fmt.Errorf("--workspace or --workspace-title is required")
		}
		value, err := client.CreateWorktree(context.Background(), request)
		if err == nil {
			printJSON(value)
		}
		return err
	case "open":
		if len(args) != 2 {
			return fmt.Errorf("usage: galpon worktree open <id>")
		}
		dashboard, err := client.Dashboard(context.Background())
		if err != nil {
			return err
		}
		worktree, ok := dashboard.Worktree(args[1])
		if !ok {
			return fmt.Errorf("worktree not found: %s", args[1])
		}
		workspace, ok := dashboard.Workspace(worktree.WorkspaceID)
		if !ok {
			return fmt.Errorf("workspace not found")
		}
		repository, ok := dashboard.Repository(worktree.RepositoryID)
		if !ok {
			return fmt.Errorf("repository not found")
		}
		renderer := callerRendererAdapter(cfg)
		rendererID, err := renderer.OpenTerminal(context.Background(), workspace, worktree, workspace.Title+" · "+repository.Title, nil)
		if err != nil {
			return err
		}
		// The Herdr app keeps no workspace view, so it returns no ID.
		if rendererID != "" {
			if err := client.SetRenderer(context.Background(), workspace.ID, renderer.Name(), renderer.Context(), rendererID); err != nil {
				return err
			}
		}
		printJSON(worktree)
		return nil
	default:
		return fmt.Errorf("unknown worktree command %q", args[0])
	}
}

func operationsCommand(cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("operations", flag.ContinueOnError)
	jsonOutput := fs.Bool("json", false, "print the versioned JSON projection")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: galpon operations [--json] <agent-id-or-title>")
	}
	client, err := ensureDaemon(cfg)
	if err != nil {
		return err
	}
	dashboard, err := client.Dashboard(context.Background())
	if err != nil {
		return err
	}
	agent := findAgent(dashboard.Agents, fs.Arg(0))
	if agent.ID == "" {
		return fmt.Errorf("agent not found: %s", fs.Arg(0))
	}
	projection, err := client.AgentOperations(context.Background(), agent.ID)
	if err != nil {
		return err
	}
	if *jsonOutput {
		printJSON(projection)
		return nil
	}
	return printOperationsText(os.Stdout, projection)
}

func formatObservedAge(timestamp int64) string {
	elapsed := max(int64(0), time.Now().UnixMilli()-timestamp)
	switch {
	case timestamp <= 0:
		return "at an unknown time"
	case elapsed < 1_000:
		return "now"
	case elapsed < 60_000:
		return fmt.Sprintf("%ds ago", elapsed/1_000)
	case elapsed < 3_600_000:
		return fmt.Sprintf("%dm ago", elapsed/60_000)
	case elapsed < 86_400_000:
		return fmt.Sprintf("%dh ago", elapsed/3_600_000)
	default:
		return fmt.Sprintf("%dd ago", elapsed/86_400_000)
	}
}

func countNoun(count int, singular, plural string) string {
	if count == 1 {
		return fmt.Sprintf("1 %s", singular)
	}
	return fmt.Sprintf("%d %s", count, plural)
}

type operationsTextWriter struct {
	writer io.Writer
	err    error
}

func (w *operationsTextWriter) printf(format string, args ...any) {
	if w.err != nil {
		return
	}
	_, w.err = fmt.Fprintf(w.writer, format, args...)
}

func (w *operationsTextWriter) println(args ...any) {
	if w.err != nil {
		return
	}
	_, w.err = fmt.Fprintln(w.writer, args...)
}

func printOperationsText(output io.Writer, projection model.AgentOperations) error {
	w := &operationsTextWriter{writer: output}
	truncated := ""
	if projection.Truncation.Truncated {
		truncated = " · more facts omitted"
	}
	w.printf("Operations · %s · %s%s\n", projection.Agent.Title, projection.Workspace.Title, truncated)
	w.printf("Summary · %s · %s · %s · %s · %s · %s\n",
		countNoun(projection.Summary.Current, "current item", "current items"), countNoun(projection.Summary.Received, "received item", "received items"),
		countNoun(projection.Summary.Delegated, "delegated item", "delegated items"), countNoun(projection.Summary.NeedsAttention, "item needing attention", "items needing attention"),
		countNoun(projection.Summary.Results, "recent result", "recent results"), countNoun(projection.Summary.Failures, "failure", "failures"))
	sections := []struct {
		title string
		items []model.WorkItem
	}{{"Current work", projection.Current}, {"Attention", projection.Attention}, {"Recent results", projection.RecentResults}}
	for _, section := range sections {
		w.println(section.title)
		if len(section.items) == 0 {
			w.println("└─ None")
		}
		for index, item := range section.items {
			printOperationsItem(w, item, "", index == len(section.items)-1)
		}
	}
	w.println("Observed activity")
	if projection.Activity == nil || len(projection.Activity.Facts) == 0 {
		w.println("└─ No current safe activity facts")
	} else {
		for index, fact := range projection.Activity.Facts {
			branch := "├─"
			if index == len(projection.Activity.Facts)-1 {
				branch = "└─"
			}
			w.printf("%s %s · %s · %s\n", branch, fact.Category, fact.Status, formatObservedAge(fact.ObservedAt))
		}
	}
	return w.err
}

func printOperationsItem(w *operationsTextWriter, item model.WorkItem, prefix string, last bool) {
	branch, nextPrefix := "├─", prefix+"│  "
	if last {
		branch, nextPrefix = "└─", prefix+"   "
	}
	direction := item.Direction
	if direction == "" {
		direction = "work"
	}
	line := fmt.Sprintf("%s%s %s · %s · %s", prefix, branch, item.Title, direction, item.Observation.State)
	if item.Observation.State == "started" && item.Observation.LeaseObservedAt > 0 {
		line += " · lease observed " + formatObservedAge(item.Observation.LeaseObservedAt)
	}
	if item.Result != nil {
		line += " · observed result: " + item.Result.Label
	}
	if item.Checkpoint != nil {
		line += " · reported: " + item.Checkpoint.Summary
	}
	if item.Observation.Lease == "stale" {
		line += " · stale observation"
	}
	w.println(line)
	for index, child := range item.Children {
		printOperationsItem(w, child, nextPrefix, index == len(item.Children)-1)
	}
}

func workCommand(cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("work", flag.ContinueOnError)
	includeSettled := fs.Bool("all", false, "include settled delegated work")
	jsonOutput := fs.Bool("json", false, "print the versioned JSON projection")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: galpon work [--all] [--json] <agent-id-or-title>")
	}
	client, err := ensureDaemon(cfg)
	if err != nil {
		return err
	}
	dashboard, err := client.Dashboard(context.Background())
	if err != nil {
		return err
	}
	agent := findAgent(dashboard.Agents, fs.Arg(0))
	if agent.ID == "" {
		return fmt.Errorf("agent not found: %s", fs.Arg(0))
	}
	projection, err := client.AgentWork(context.Background(), agent.ID, *includeSettled)
	if err != nil {
		return err
	}
	if *jsonOutput {
		printJSON(map[string]any{"version": 1, "agent": agent.Title, "work": projection.Items, "returnedRoots": projection.ReturnedRoots, "returnedItems": projection.ReturnedItems, "truncated": projection.Truncated})
		return nil
	}
	truncated := ""
	if projection.Truncated {
		truncated = " · more omitted"
	}
	fmt.Printf("Delegations · %s (%d items in %d roots%s)\n", agent.Title, projection.ReturnedItems, projection.ReturnedRoots, truncated)
	if len(projection.Items) == 0 {
		if *includeSettled {
			fmt.Println("└─ No delegated work")
		} else {
			fmt.Println("└─ No active delegated work")
		}
		return nil
	}
	for index, item := range projection.Items {
		printWorkItem(item, "", index == len(projection.Items)-1)
	}
	return nil
}

func printWorkItem(item model.WorkItem, prefix string, last bool) {
	branch := "├─"
	nextPrefix := prefix + "│  "
	if last {
		branch = "└─"
		nextPrefix = prefix + "   "
	}
	line := fmt.Sprintf("%s%s %s · %s", prefix, branch, item.Title, item.Observation.State)
	if item.Checkpoint != nil {
		line += fmt.Sprintf(" · %s: %s [reported]", item.Checkpoint.Phase, item.Checkpoint.Summary)
	}
	if item.Observation.Lease == "stale" {
		line += " · stale observation"
	}
	fmt.Println(line)
	for index, child := range item.Children {
		printWorkItem(child, nextPrefix, index == len(item.Children)-1)
	}
}

func agentCommand(cfg config.Config, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("agent needs create, open, send, show, rename, view, worktree, export, or import")
	}
	client, err := ensureDaemon(cfg)
	if err != nil {
		return err
	}
	switch args[0] {
	case "create":
		if len(args) < 2 {
			return fmt.Errorf("usage: galpon agent create <title> --workspace <id> [placement options]")
		}
		fs := flag.NewFlagSet("agent create", flag.ContinueOnError)
		harness := fs.String("harness", "", "pi-app, claude-app, codex-app, pi, claude, or codex; uses configured default; pi-app, claude-app and codex-app open the agent in a tab of the Herdr app; omitted forks inherit the source; another harness converts saved history and attachments")
		ws := fs.String("workspace", "", "workspace ID")
		role := fs.String("role", "", "optional agent role")
		contextAgent := fs.String("context-agent", "", "agent context source")
		placementOptions := addPlacementFlags(fs)
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		dashboard, err := client.Dashboard(context.Background())
		if err != nil {
			return err
		}
		workspace := findWorkspace(dashboard.Workspaces, *ws)
		if workspace.ID == "" {
			return fmt.Errorf("workspace not found: %s", *ws)
		}
		contextID := ""
		if *contextAgent != "" {
			source := findAgent(dashboard.Agents, *contextAgent)
			if source.ID == "" {
				return fmt.Errorf("context agent not found: %s", *contextAgent)
			}
			contextID = source.ID
		}
		placement, err := placementOptions.request(dashboard)
		if err != nil {
			return err
		}
		value, err := client.CreateAgent(context.Background(), app.CreateAgentRequest{Harness: *harness, Title: args[1], Role: *role, WorkspaceID: workspace.ID, ContextAgentID: contextID, Placement: placement})
		if err == nil {
			value, err = client.OpenAgent(context.Background(), value.ID, true)
		}
		if err == nil {
			printJSON(value)
		}
		return err
	case "export":
		if len(args) != 3 {
			return fmt.Errorf("usage: galpon agent export <agent> <file>")
		}
		dashboard, err := client.Dashboard(context.Background())
		if err != nil {
			return err
		}
		agent := findAgent(dashboard.Agents, args[1])
		if agent.ID == "" {
			return fmt.Errorf("agent not found: %s", args[1])
		}
		path, err := filepath.Abs(args[2])
		if err != nil {
			return err
		}
		result, err := client.ExportConversation(context.Background(), agent.ID, path)
		if err == nil {
			printJSON(result)
		}
		return err
	case "import":
		if len(args) < 2 {
			return fmt.Errorf("usage: galpon agent import <file> --workspace <id> [--title title] [--role role] [placement options]")
		}
		fs := flag.NewFlagSet("agent import", flag.ContinueOnError)
		ws := fs.String("workspace", "", "workspace ID")
		title := fs.String("title", "", "agent title; defaults to the exported title")
		role := fs.String("role", "", "agent role; defaults to the exported role")
		placementOptions := addPlacementFlags(fs)
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		dashboard, err := client.Dashboard(context.Background())
		if err != nil {
			return err
		}
		workspace := findWorkspace(dashboard.Workspaces, *ws)
		if workspace.ID == "" {
			return fmt.Errorf("workspace not found: %s", *ws)
		}
		placement, err := placementOptions.request(dashboard)
		if err != nil {
			return err
		}
		path, err := filepath.Abs(args[1])
		if err != nil {
			return err
		}
		result, err := client.ImportConversation(context.Background(), app.ImportConversationRequest{Path: path, Title: *title, Role: *role, WorkspaceID: workspace.ID, Placement: placement})
		if err == nil {
			result.Agent, err = client.OpenAgent(context.Background(), result.Agent.ID, true)
		}
		if err == nil {
			printJSON(result)
		}
		return err
	case "send":
		if len(args) < 3 {
			return fmt.Errorf("usage: galpon agent send <id> <message>")
		}
		message, err := client.Send(context.Background(), args[1], strings.Join(args[2:], " "))
		if err == nil {
			printJSON(message)
		}
		return err
	case "open":
		if len(args) != 2 {
			return fmt.Errorf("usage: galpon agent open <id>")
		}
		value, err := client.OpenAgent(context.Background(), args[1], true)
		if err == nil {
			printJSON(value)
		}
		return err
	case "show":
		if len(args) != 2 {
			return fmt.Errorf("usage: galpon agent show <id>")
		}
		value, err := client.Agent(context.Background(), args[1])
		if err == nil {
			printJSON(value)
		}
		return err
	case "rename":
		if len(args) < 3 {
			return fmt.Errorf("usage: galpon agent rename <id> <new name>")
		}
		value, err := client.RenameAgent(context.Background(), args[1], strings.Join(args[2:], " "))
		if err == nil {
			printJSON(value)
		}
		return err
	case "view":
		if len(args) != 3 || (args[2] != "app" && args[2] != "terminal") {
			return fmt.Errorf("usage: galpon agent view <id> app|terminal")
		}
		value, err := client.SetAgentView(context.Background(), args[1], args[2])
		if err == nil {
			printJSON(value)
		}
		return err
	case "worktree":
		return agentWorktreeCommand(client, args[1:])
	default:
		return fmt.Errorf("unknown agent command %q", args[0])
	}
}

type placementFlags struct {
	repository, remote, ref, placementAgent, cwd *string
	share                                        *bool
	secondary                                    repeatedFlag
}

func addPlacementFlags(fs *flag.FlagSet) *placementFlags {
	value := &placementFlags{
		repository:     fs.String("repo", "", "primary repository"),
		remote:         fs.String("remote", "", "primary source remote"),
		ref:            fs.String("ref", "", "primary source reference"),
		placementAgent: fs.String("placement-agent", "", "agent placement source"),
		share:          fs.Bool("share", false, "share the source agent worktrees exactly"),
		cwd:            fs.String("cwd", "", "absolute directory for no managed worktree"),
	}
	fs.Var(&value.secondary, "secondary", "secondary repository as repo[,remote[,ref]]; repeatable")
	return value
}

func (p *placementFlags) request(dashboard model.Dashboard) (app.AgentPlacementRequest, error) {
	switch {
	case *p.cwd != "":
		return app.AgentPlacementRequest{Type: "none", CWD: *p.cwd}, nil
	case *p.placementAgent != "":
		source := findAgent(dashboard.Agents, *p.placementAgent)
		if source.ID == "" {
			return app.AgentPlacementRequest{}, fmt.Errorf("placement agent not found: %s", *p.placementAgent)
		}
		return app.AgentPlacementRequest{Type: "agent", SourceAgentID: source.ID, Share: *p.share}, nil
	}
	if strings.TrimSpace(*p.repository) == "" {
		if strings.TrimSpace(*p.remote) != "" || strings.TrimSpace(*p.ref) != "" || len(p.secondary) != 0 {
			return app.AgentPlacementRequest{}, fmt.Errorf("--repo is required when worktree placement options are set")
		}
		return app.AgentPlacementRequest{Type: "directory"}, nil
	}
	repo := findRepository(dashboard.Repositories, *p.repository)
	if repo.ID == "" {
		return app.AgentPlacementRequest{}, fmt.Errorf("repository not found: %s", *p.repository)
	}
	placement := app.AgentPlacementRequest{Type: "worktrees"}
	placement.Worktrees = append(placement.Worktrees, app.AgentPlacementWorktreeRequest{RepositoryID: repo.ID, Remote: *p.remote, Ref: *p.ref, FetchFirst: true})
	for _, raw := range p.secondary {
		parts := strings.SplitN(raw, ",", 3)
		repo := findRepository(dashboard.Repositories, parts[0])
		if repo.ID == "" {
			return app.AgentPlacementRequest{}, fmt.Errorf("secondary repository not found: %s", parts[0])
		}
		entry := app.AgentPlacementWorktreeRequest{RepositoryID: repo.ID, FetchFirst: true}
		if len(parts) > 1 {
			entry.Remote = parts[1]
		}
		if len(parts) > 2 {
			entry.Ref = parts[2]
		}
		placement.Worktrees = append(placement.Worktrees, entry)
	}
	return placement, nil
}

func cleanupCommand(cfg config.Config, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: galpon cleanup")
	}
	client, err := ensureDaemon(cfg)
	if err != nil {
		return err
	}
	result, err := client.Cleanup(context.Background())
	if err != nil {
		return err
	}
	printJSON(result)
	return nil
}

func checkpointCommand(cfg config.Config, args []string) error {
	if len(args) == 0 || (args[0] != "create" && args[0] != "restore") {
		return fmt.Errorf("checkpoint needs create or restore")
	}
	action := args[0]
	fs := flag.NewFlagSet("checkpoint "+action, flag.ContinueOnError)
	passphraseFile := fs.String("passphrase-file", "", "read the checkpoint passphrase from a file")
	allowLocalRemotes := fs.Bool("allow-local-remotes", false, "allow checkpoint refs on local filesystem remotes")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: galpon checkpoint %s [--passphrase-file path] <file>", action)
	}
	passphrase, err := readCheckpointPassphrase(*passphraseFile, action == "create")
	if err != nil {
		return err
	}
	client, err := ensureDaemon(cfg)
	if err != nil {
		return err
	}
	if action == "create" {
		result, err := client.CreateCheckpoint(context.Background(), fs.Arg(0), passphrase, *allowLocalRemotes)
		if err == nil {
			printJSON(result)
		}
		return err
	}
	result, err := client.RestoreCheckpoint(context.Background(), fs.Arg(0), passphrase)
	if err == nil {
		printJSON(result)
	}
	return err
}

func readCheckpointPassphrase(filePath string, confirm bool) (string, error) {
	if strings.TrimSpace(filePath) != "" {
		data, err := os.ReadFile(filePath)
		if err != nil {
			return "", fmt.Errorf("read checkpoint passphrase: %w", err)
		}
		value := strings.TrimRight(string(data), "\r\n")
		if value == "" {
			return "", fmt.Errorf("checkpoint passphrase is empty")
		}
		return value, nil
	}
	if value, ok := os.LookupEnv("GALPON_CHECKPOINT_PASSPHRASE"); ok {
		if value == "" {
			return "", fmt.Errorf("GALPON_CHECKPOINT_PASSPHRASE is empty")
		}
		return value, nil
	}
	input := int(os.Stdin.Fd())
	if !term.IsTerminal(input) {
		return "", fmt.Errorf("set GALPON_CHECKPOINT_PASSPHRASE or use --passphrase-file")
	}
	_, _ = fmt.Fprint(os.Stderr, "Checkpoint passphrase: ")
	secret, err := term.ReadPassword(input)
	_, _ = fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if len(secret) == 0 {
		return "", fmt.Errorf("checkpoint passphrase is empty")
	}
	if confirm {
		_, _ = fmt.Fprint(os.Stderr, "Confirm checkpoint passphrase: ")
		repeated, err := term.ReadPassword(input)
		_, _ = fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		if string(secret) != string(repeated) {
			return "", fmt.Errorf("checkpoint passphrases do not match")
		}
	}
	return string(secret), nil
}

// piCommand runs the Pi of an agent: galpon pi run [--app] <agent-id>. With
// --app, Pi runs in RPC mode for the app host of the Herdr app, which reads
// its stdout and writes its stdin.
func piCommand(cfg config.Config, args []string) error {
	appView := len(args) == 3 && args[1] == "--app"
	if appView {
		args = []string{args[0], args[2]}
	}
	if len(args) != 2 || args[0] != "run" {
		return fmt.Errorf("usage: galpon pi run [--app] <agent-id>")
	}
	// First, before anything starts a process that would get the token.
	resumeToken := takeProgramResumeToken()
	client, err := ensureDaemon(cfg)
	if err != nil {
		return err
	}
	view, err := client.Agent(context.Background(), args[1])
	if err != nil {
		return err
	}
	dashboard, err := client.Dashboard(context.Background())
	if err != nil {
		return err
	}
	workspace, ok := dashboard.Workspace(view.Agent.WorkspaceID)
	if !ok {
		return fmt.Errorf("workspace not found")
	}
	worktree, ok := dashboard.PrimaryWorktree(view.Agent)
	if !ok {
		if view.Agent.Placement.Type != "none" || view.Agent.Placement.CWD == "" {
			return fmt.Errorf("agent primary worktree not found")
		}
		worktree = model.Worktree{Path: view.Agent.Placement.CWD}
	}
	if view.Agent.Harness() != model.HarnessPi {
		return fmt.Errorf("agent %s uses %s; use galpon runtime run instead", view.Agent.Title, model.HarnessLabel(view.Agent.Kind))
	}
	assets, err := piagent.Materialize(cfg.StateDir)
	if err != nil {
		return err
	}
	contextSessionPath, err := piagent.ForkSource(cfg.StateDir, view.Agent, func(id string) model.Agent {
		source, _ := dashboard.Agent(id)
		return source
	})
	if err != nil {
		return err
	}
	folder, err := app.PrepareAgentFolder(cfg.StateDir, dashboard, view.Agent)
	if err != nil {
		return err
	}
	instructions := app.FolderInstructions(folder, model.HarnessPi)
	// A daemon of an older build has no fork note. The agent starts without it.
	if fork, err := client.ForkInstructions(context.Background(), view.Agent.ID); err == nil && fork != "" {
		instructions += " " + fork
	}
	commandLine := piagent.Command(cfg, assets, view.Agent, contextSessionPath)
	if appView {
		commandLine = piagent.AppCommand(cfg, assets, view.Agent, contextSessionPath)
	}
	command := exec.Command(commandLine[0], commandLine[1:]...)
	command.Dir = worktree.Path
	runtimeID := uuid.NewString()
	if err := client.PrepareRuntime(context.Background(), view.Agent.ID, runtimeID); err != nil {
		return err
	}
	protocol, err := client.CommunicationProtocol(context.Background())
	if err != nil {
		return err
	}
	command.Env = append(os.Environ(),
		"GALPON_SOCKET="+cfg.Socket,
		fmt.Sprintf("GALPON_PROTOCOL_GENERATION=%d", protocol.Generation),
		"GALPON_AGENT_ID="+view.Agent.ID,
		"GALPON_AGENT_TITLE="+view.Agent.Title,
		"GALPON_AGENT_ROLE="+view.Agent.Role,
		"GALPON_WORKSPACE_ID="+workspace.ID,
		"GALPON_WORKSPACE_TITLE="+workspace.Title,
		"GALPON_RUNTIME_ID="+runtimeID,
		"GALPON_PI_EXTENSION="+assets.Extension,
		"GALPON_PLACEMENT="+app.PlacementDescription(dashboard, view.Agent),
		"GALPON_FOLDER_INSTRUCTIONS="+instructions,
	)
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	// After a restart, the terminal runs this command again, not only its Pi.
	reportProgramResume(resumeToken, append(app.LaunchEnvironment(cfg), "galpon", "pi", "run", view.Agent.ID))
	err = command.Run()
	stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = client.StopRuntime(stopCtx, view.Agent.ID, runtimeID, errorText(err))
	return err
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func herdrCommand(cfg config.Config, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("herdr needs install, config, new-agent, fork-agent, new-repository, or operations")
	}
	switch args[0] {
	case "config":
		fmt.Print(herdr.PopupConfig())
		return nil
	case "new-agent":
		return runHerdrTUI(cfg, tui.StartupNewAgent)
	case "fork-agent":
		return runHerdrTUI(cfg, tui.StartupForkAgent)
	case "new-repository":
		return runHerdrTUI(cfg, tui.StartupNewRepository)
	case "operations":
		return runHerdrTUI(cfg, tui.StartupOperations)
	case "install":
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		path := os.Getenv("HERDR_CONFIG_PATH")
		if path == "" {
			path = filepath.Join(home, ".config", "herdr", "config.toml")
		}
		if err := herdr.InstallPopup(path); err != nil {
			return err
		}
		fmt.Println("Installed the Ctrl-K and Ctrl-Alt-N Galpon popups in", path)
		fmt.Println("Run: herdr server reload-config")
		return nil
	default:
		return fmt.Errorf("unknown herdr command %q", args[0])
	}
}

func snapshotCommand(cfg config.Config, args ...[]string) error {
	flags := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	width := flags.Int("width", 120, "terminal columns")
	height := flags.Int("height", 40, "terminal rows")
	surface := flags.String("view", "control", "control or new-agent")
	data := flags.String("data", "", "read a dashboard JSON file instead of contacting the daemon")
	if len(args) > 0 {
		if err := flags.Parse(args[0]); err != nil {
			return err
		}
	}
	if *width < 20 || *width > 500 || *height < 10 || *height > 200 {
		return fmt.Errorf("use 20–500 columns and 10–200 rows")
	}
	var dashboard model.Dashboard
	if *data != "" {
		content, err := os.ReadFile(*data)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(content, &dashboard); err != nil {
			return err
		}
	} else {
		client, err := ensureDaemon(cfg)
		if err != nil {
			return err
		}
		dashboard, err = client.Dashboard(context.Background())
		if err != nil {
			return err
		}
	}
	route := tui.StartupRoute{}
	switch *surface {
	case "control":
	case "new-agent":
		route.Target = tui.StartupNewAgent
	default:
		return fmt.Errorf("unknown snapshot view %q", *surface)
	}
	lipgloss.SetColorProfile(termenv.TrueColor)
	fmt.Print(tui.Snapshot(dashboard, *width, *height, route))
	return nil
}

func printJSON(value any) {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
}
