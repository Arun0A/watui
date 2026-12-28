package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"watui/internal/config"
	"watui/internal/daemon"
	"watui/internal/domain"
	"watui/internal/media"
	"watui/internal/notify"
	"watui/internal/ui"
	"watui/internal/update"
	"watui/internal/version"
	"watui/internal/whatsapp"
)

func main() {
	if exe, err := os.Executable(); err == nil {
		if realExe, err := filepath.EvalSymlinks(exe); err == nil {
			update.CleanupOldBinaries(filepath.Dir(realExe))
		} else {
			update.CleanupOldBinaries(filepath.Dir(exe))
		}
	}

	defaultDB := config.DefaultDBPath()
	versionFlag := flag.Bool("version", false, "Print watui version and exit")
	flag.BoolVar(versionFlag, "v", false, "Print watui version and exit (shorthand)")
	updateFlag := flag.Bool("update", false, "Check and update watui to the latest release")
	flag.BoolVar(updateFlag, "u", false, "Check and update watui to the latest release (shorthand)")
	dbPath := flag.String("db", "", "Path to SQLite session and cache database (default: "+defaultDB+")")
	logFile := flag.String("log-file", "", "File to write protocol and network logs to (disabled by default)")
	logLevel := flag.String("log", "WARN", "Protocol log level (DEBUG, INFO, WARN, ERROR)")
	noTui := flag.Bool("no-tui", false, "Send message via CLI without opening TUI: watui --no-tui <jid> <message>")
	flag.BoolVar(noTui, "send", false, "Send message via CLI (alias for --no-tui)")
	cliMode := flag.Bool("cli", false, "Run in headless CLI stream mode instead of interactive TUI")
	jsonOutput := flag.Bool("json", false, "Print output as raw JSON (used with -cli and --no-tui)")
	daemonMode := flag.Bool("daemon", false, "Run in background notification daemon mode (start, stop, status, restart)")
	flag.BoolVar(daemonMode, "d", false, "Run in background notification daemon mode (shorthand)")
	daemonWorker := flag.Bool("daemon-worker", false, "Internal background worker process")
	clearClipboard := flag.Bool("clear-clipboard", false, "Clear all cached clipboard files and exit")
	logoutFlag := flag.Bool("logout", false, "Log out the user, unlink the session, and clean up database and cached data")

	configHelp := "Path to optional YAML or JSON config file (default: ./watui.yaml"
	if runtime.GOOS != "windows" {
		configHelp += " or ~/.config/watui/config.yaml)"
	} else {
		configHelp += ")"
	}
	configFile := flag.String("config", "", configHelp)

	flag.Usage = func() {
		out := flag.CommandLine.Output()
		fmt.Fprintf(out, "Usage of %s:\n", os.Args[0])
		fmt.Fprintf(out, "  -v, --version\n    \tPrint watui version and exit\n")
		fmt.Fprintf(out, "  -u, --update\n    \tCheck and update watui to the latest release\n")
		fmt.Fprintf(out, "  --logout\n    \tLog out of WhatsApp, unlink session, and clean up all database and cached data\n")
		fmt.Fprintf(out, "  --clear-clipboard\n    \tClear all cached clipboard files and exit\n")
		fmt.Fprintf(out, "  --no-tui <jid> <msg>\n    \tSend a message directly via CLI without launching TUI\n")
		fmt.Fprintf(out, "  -cli\n    \tRun in headless CLI stream mode instead of interactive TUI\n")
		fmt.Fprintf(out, "  -config string\n    \t%s\n", configHelp)
		fmt.Fprintf(out, "  -d -daemon\n    \tRun in background notification daemon mode (start, stop, status, restart, reload)\n")
		fmt.Fprintf(out, "  -db string\n    \tPath to SQLite session and cache database (default: %s)\n", defaultDB)
		fmt.Fprintf(out, "  -json\n    \tPrint output as raw JSON (used with -cli and --no-tui)\n")
		fmt.Fprintf(out, "  -log string\n    \tProtocol log level (DEBUG, INFO, WARN, ERROR) (default \"WARN\")\n")
		fmt.Fprintf(out, "  -log-file string\n    \tFile to write protocol and network logs to (disabled by default)\n")
	}
	flag.Parse()

	if *versionFlag || (len(flag.Args()) > 0 && flag.Args()[0] == "version") {
		notice := update.CheckUpdateNotice(version.Version)
		fmt.Printf("watui %s%s\n", strings.TrimPrefix(version.Version, "v"), notice)
		os.Exit(0)
	}

	// Load declarative configuration
	appCfg, err := config.Load(*configFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading configuration: %v\n", err)
		os.Exit(1)
	}

	finalDBPath := *dbPath
	if finalDBPath == "" {
		if appCfg.GetDBPath() != "" {
			finalDBPath = appCfg.GetDBPath()
		} else {
			finalDBPath = defaultDB
		}
	}
	finalDBPath = config.ResolveDBPath(finalDBPath)

	if *updateFlag || (len(flag.Args()) > 0 && flag.Args()[0] == "update") {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if err := update.PerformSelfUpdate(ctx, version.Version, finalDBPath); err != nil {
			fmt.Fprintf(os.Stderr, "Update failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *logoutFlag || (len(flag.Args()) > 0 && flag.Args()[0] == "logout") {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if err := runLogout(ctx, finalDBPath, appCfg); err != nil {
			fmt.Fprintf(os.Stderr, "Logout failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *clearClipboard {
		if err := ui.ClearClipboardCache(); err != nil {
			fmt.Fprintf(os.Stderr, "Error clearing clipboard cache: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("Clipboard cache cleared successfully.")
		return
	}

	// Determine daemon subcommand if specified
	subcommand := ""
	args := flag.Args()
	var sendArgs []string
	if len(args) > 0 {
		switch args[0] {
		case "clear-clipboard", "clean-clipboard":
			if err := ui.ClearClipboardCache(); err != nil {
				fmt.Fprintf(os.Stderr, "Error clearing clipboard cache: %v\n", err)
				os.Exit(1)
			}
			fmt.Println("Clipboard cache cleared successfully.")
			return
		case "daemon":
			*daemonMode = true
			if len(args) > 1 {
				subcommand = args[1]
			} else {
				subcommand = "start"
			}
		case "start", "stop", "status", "restart", "reload":
			*daemonMode = true
			subcommand = args[0]
		case "send":
			*noTui = true
			sendArgs = args[1:]
		}
	}
	if *noTui && len(sendArgs) == 0 {
		sendArgs = args
	}
	if *daemonMode && subcommand == "" {
		if len(args) > 0 && (args[0] == "start" || args[0] == "stop" || args[0] == "status" || args[0] == "restart" || args[0] == "reload") {
			subcommand = args[0]
		} else {
			subcommand = "start"
		}
	}

	// 1. Worker Mode: Detached headless daemon background execution
	if *daemonWorker {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		sigChan := make(chan os.Signal, 1)
		signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

		runDaemonWorker(ctx, cancel, sigChan, finalDBPath, appCfg, *logFile, *logLevel)
		return
	}

	// 2. Daemon Management: start, stop, status, restart, reload
	if *daemonMode {
		switch subcommand {
		case "start":
			if err := startDaemon(finalDBPath, appCfg, *configFile, *logFile); err != nil {
				fmt.Fprintf(os.Stderr, "Error starting daemon: %v\n", err)
				os.Exit(1)
			}
			return
		case "stop":
			stopDaemon(finalDBPath)
			return
		case "status":
			statusDaemon(finalDBPath, appCfg, *logFile)
			return
		case "restart":
			if err := restartDaemon(finalDBPath, appCfg, *configFile, *logFile); err != nil {
				fmt.Fprintf(os.Stderr, "Error restarting daemon: %v\n", err)
				os.Exit(1)
			}
			return
		case "reload":
			pidFile := daemon.PIDFilePath(finalDBPath)
			if running, pid := daemon.IsRunning(pidFile); running {
				remote, err := daemon.ConnectRemote(finalDBPath)
				if err != nil {
					fmt.Fprintf(os.Stderr, "Error connecting to daemon: %v\n", err)
					os.Exit(1)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				err = remote.ReloadConfig(ctx)
				cancel()
				remote.Disconnect()
				if err != nil {
					fmt.Fprintf(os.Stderr, "Error reloading daemon config: %v\n", err)
					os.Exit(1)
				}
				fmt.Printf("Status: RELOADED (PID %d)\n", pid)
				return
			}
			fmt.Println("Status: STOPPED (daemon is not running)")
			return
		default:
			fmt.Printf("Unknown daemon action: '%s'. Valid actions: start, stop, status, restart, reload\n", subcommand)
			os.Exit(1)
		}
	}

	// 3. Headless CLI message sending: --no-tui <jid> <message>
	if *noTui {
		if len(sendArgs) == 0 {
			outputError(os.Stderr, "missing target JID and message\nUsage: watui --no-tui <jid|phone> <message>\nExample: watui --no-tui 123456789@s.whatsapp.net \"Hello from terminal\"", *jsonOutput)
			os.Exit(1)
		}

		targetJID := sendArgs[0]
		messageText, err := readMessageBody(sendArgs, os.Stdin)
		if err != nil {
			outputError(os.Stderr, err.Error(), *jsonOutput)
			os.Exit(1)
		}
		if messageText == "" {
			outputError(os.Stderr, "message body cannot be empty\nUsage: watui --no-tui <jid|phone> <message>", *jsonOutput)
			os.Exit(1)
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var adapter domain.WhatsAppAdapter
		isRemote := false

		pidFile := daemon.PIDFilePath(finalDBPath)
		if running, _ := daemon.IsRunning(pidFile); running {
			remote, err := daemon.ConnectRemote(finalDBPath)
			if err == nil {
				adapter = remote
				isRemote = true
			}
		}

		if !isRemote {
			var err error
			adapter, err = whatsapp.NewAdapter(ctx, whatsapp.Config{
				DBPath:     finalDBPath,
				LogFile:    *logFile,
				LogLevel:   *logLevel,
				DeviceName: appCfg.GetDeviceName(),
				AppConfig:  appCfg,
			})
			if err != nil {
				outputError(os.Stderr, fmt.Sprintf("failed to initialize adapter: %v", err), *jsonOutput)
				os.Exit(1)
			}
		}

		err = executeNoTuiSend(ctx, adapter, isRemote, targetJID, messageText, *jsonOutput, os.Stdout, os.Stderr)
		if err != nil {
			os.Exit(1)
		}
		return
	}

	// 3. Set up context and termination signals for foreground execution
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	// 4. Emacs-Style Client/Daemon Integration:
	// If the background daemon is running, attach via local IPC!
	// This makes startup instantaneous, keeps the daemon running, and silences notifications while TUI is open.
	var adapter domain.WhatsAppAdapter
	isRemote := false

	pidFile := daemon.PIDFilePath(finalDBPath)
	if running, _ := daemon.IsRunning(pidFile); running {
		remote, err := daemon.ConnectRemote(finalDBPath)
		if err == nil {
			adapter = remote
			isRemote = true
		}
	}

	alreadyConnected := false
	if !isRemote {
		// Standalone mode: daemon is not running, initialize direct local adapter
		var err error
		adapter, err = whatsapp.NewAdapter(ctx, whatsapp.Config{
			DBPath:     finalDBPath,
			LogFile:    *logFile,
			LogLevel:   *logLevel,
			DeviceName: appCfg.GetDeviceName(),
			AppConfig:  appCfg,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error initializing adapter: %v\n", err)
			os.Exit(1)
		}

		// Pairing Check: if not logged in, display QR code first
		if !adapter.IsLoggedIn() {
			fmt.Println("───────────────────────────────────────────────────────")
			fmt.Println(" watui - Native WhatsApp TUI (First-time Pairing)")
			fmt.Println("───────────────────────────────────────────────────────")
			fmt.Println("[*] No existing session found in", finalDBPath)
			fmt.Println("[*] Generating pairing QR code...")

			connectedChan := make(chan struct{})
			failedChan := make(chan string, 1)
			var sawPairingAttempt atomic.Bool
			adapter.OnStatus(func(status domain.ConnectionStatus) {
				switch status {
				case domain.StatusWaitingQR:
					sawPairingAttempt.Store(true)
				case domain.StatusConnected:
					if adapter.IsLoggedIn() {
						select {
						case <-connectedChan:
						default:
							close(connectedChan)
						}
					}
				case domain.StatusClientOutdated:
					select {
					case failedChan <- "WhatsApp client version is outdated. Please update watui and try again.":
					default:
					}
				case domain.StatusDisconnected:
					if sawPairingAttempt.Load() && !adapter.IsLoggedIn() {
						select {
						case failedChan <- "":
						default:
						}
					}
				}
			})

			err = adapter.Connect(ctx)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Connection failed: %v\n", err)
				os.Exit(1)
			}

			select {
			case <-connectedChan:
				fmt.Println("[*] Pairing and session handshake complete! Launching...")
				alreadyConnected = true
			case reason := <-failedChan:
				if reason != "" {
					fmt.Fprintf(os.Stderr, "\n[!] %s\n", reason)
				}
				adapter.Disconnect()
				os.Exit(1)
			case <-sigChan:
				fmt.Println("\n[*] Pairing aborted.")
				adapter.Disconnect()
				return
			}
		}
	}

	if !*cliMode && !alreadyConnected {
		// Connect asynchronously in background so TUI launches quickly and status is synchronized
		go func() {
			_ = adapter.Connect(ctx)
		}()
	}

	// 5. CLI Stream Mode
	if *cliMode {
		fmt.Println("───────────────────────────────────────────────────────")
		fmt.Println(" watui - Stream CLI Mode (Listening for messages)")
		if appCfg.SourcePath != "" {
			fmt.Printf(" Loaded configuration from %s\n", appCfg.SourcePath)
		}
		fmt.Println("───────────────────────────────────────────────────────")

		if !isRemote && !alreadyConnected {
			err = adapter.Connect(ctx)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Connection failed: %v\n", err)
				os.Exit(1)
			}
		}

		adapter.OnMessage(func(msg domain.Message) {
			if appCfg.IsHidden(msg.ChatID, msg.ChatName, msg.SenderName) || adapter.IsChatArchived(msg.ChatID) {
				return
			}
			fmt.Println("\n================ [ NEW MESSAGE RECEIVED ] ================")
			if *jsonOutput {
				data, _ := json.MarshalIndent(msg, "", "  ")
				fmt.Println(string(data))
			} else {
				fmt.Printf(" Message ID : %s\n", msg.ID)
				fmt.Printf(" Chat ID    : %s\n", msg.ChatID)
				fmt.Printf(" Sender     : %s (%s)\n", msg.SenderName, msg.Sender)
				fmt.Printf(" Timestamp  : %s\n", msg.Timestamp.Format("2006-01-02 15:04:05"))
				fmt.Printf(" Type       : %s\n", msg.Type)
				fmt.Printf(" From Me    : %t\n", msg.IsFromMe)
				fmt.Printf(" Content    : %s\n", msg.Body)
			}
			fmt.Println("==========================================================")
		})

		<-sigChan
		fmt.Println("\n[*] Shutting down...")
		cancel()
		adapter.Disconnect()
		return
	}

	if appCfg.GetExpireMediaHours() > 0 {
		go func() {
			_, _ = media.CleanExpiredMedia(appCfg.GetExpireMediaHours())
		}()
	}

	uiModel := ui.NewModel(ctx, adapter, appCfg)
	programOpts := []tea.ProgramOption{tea.WithAltScreen()}
	if appCfg.GetNotificationConfig().NotifyWhenUnfocused {
		programOpts = append(programOpts, tea.WithReportFocus())
	}
	p := tea.NewProgram(uiModel, programOpts...)

	go func() {
		<-sigChan
		p.Quit()
	}()

	finalModel, err := p.Run()
	if finalM, ok := finalModel.(*ui.Model); ok && finalM != nil {
		finalM.CleanupOnExit()
	} else if uiModel != nil {
		uiModel.CleanupOnExit()
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error running TUI: %v\n", err)
		os.Exit(1)
	}

	cancel()
	adapter.Disconnect()
}

func startDaemon(dbPath string, appCfg *config.Config, configFile, customLog string) error {
	pidFile := daemon.PIDFilePath(dbPath)
	if running, pid := daemon.IsRunning(pidFile); running {
		fmt.Printf("Status: RUNNING (PID %d)\n", pid)
		return nil
	}

	// Verify that user is paired before launching background daemon
	testCtx, testCancel := context.WithTimeout(context.Background(), 5*time.Second)
	adapter, err := whatsapp.NewAdapter(testCtx, whatsapp.Config{
		DBPath: dbPath,
	})
	if err != nil {
		testCancel()
		return fmt.Errorf("failed to open session: %w", err)
	}
	loggedIn := adapter.IsLoggedIn()
	adapter.Disconnect()
	testCancel()

	if !loggedIn {
		return fmt.Errorf("no active WhatsApp session found. Run 'watui' first to link your account via QR code before starting the daemon")
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to determine executable path: %w", err)
	}

	args := []string{"--daemon-worker", "--db", dbPath}
	if configFile != "" {
		if abs, err := filepath.Abs(configFile); err == nil {
			args = append(args, "--config", abs)
		} else {
			args = append(args, "--config", configFile)
		}
	}

	cmd := exec.Command(exe, args...)

	loggingEnabled := customLog != "" || appCfg.IsDaemonLogEnabled()
	var logFileHandle *os.File
	if loggingEnabled {
		logPath := customLog
		if logPath == "" {
			logPath = appCfg.ResolveDaemonLogPath(dbPath)
		}
		logDir := filepath.Dir(logPath)
		_ = os.MkdirAll(logDir, 0755)

		var err error
		logFileHandle, err = os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			return fmt.Errorf("failed to open log file %s: %w", logPath, err)
		}
		defer logFileHandle.Close()

		cmd.Stdout = logFileHandle
		cmd.Stderr = logFileHandle
		cmd.Args = append(cmd.Args, "--log-file", logPath)
	} else {
		devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		if err == nil {
			defer devNull.Close()
			cmd.Stdout = devNull
			cmd.Stderr = devNull
		}
	}
	cmd.Stdin = nil
	daemon.DetachProcess(cmd)

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to spawn daemon process: %w", err)
	}

	// Record PID
	_ = daemon.WritePID(pidFile, cmd.Process.Pid)

	// Verify child process initialized
	time.Sleep(500 * time.Millisecond)
	if running, _ := daemon.IsRunning(pidFile); !running {
		if loggingEnabled {
			logPath := customLog
			if logPath == "" {
				logPath = appCfg.ResolveDaemonLogPath(dbPath)
			}
			return fmt.Errorf("daemon exited prematurely. Check logs at: %s", logPath)
		}
		return fmt.Errorf("daemon exited prematurely")
	}

	fmt.Printf("Status: RUNNING (PID %d)\n", cmd.Process.Pid)
	return nil
}

func stopDaemon(dbPath string) {
	pidFile := daemon.PIDFilePath(dbPath)
	running, pid, err := daemon.Stop(pidFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error stopping daemon: %v\n", err)
		os.Exit(1)
	}
	daemon.CleanupIPC(dbPath)
	if !running {
		fmt.Println("Status: STOPPED")
		return
	}
	fmt.Printf("Status: STOPPED (PID %d)\n", pid)
}

func statusDaemon(dbPath string, appCfg *config.Config, customLog string) {
	pidFile := daemon.PIDFilePath(dbPath)
	running, pid := daemon.IsRunning(pidFile)
	if running {
		fmt.Printf("Status: RUNNING (PID %d)\n", pid)
		if customLog != "" {
			fmt.Printf("Log file: %s\n", customLog)
		} else if appCfg.IsDaemonLogEnabled() {
			fmt.Printf("Log file: %s\n", appCfg.ResolveDaemonLogPath(dbPath))
		}
	} else {
		fmt.Println("Status: STOPPED")
	}
}

func restartDaemon(dbPath string, appCfg *config.Config, configFile, customLog string) error {
	pidFile := daemon.PIDFilePath(dbPath)
	if running, pid, _ := daemon.Stop(pidFile); running {
		fmt.Printf("Status: STOPPED (PID %d)\n", pid)
		time.Sleep(300 * time.Millisecond)
	}
	daemon.CleanupIPC(dbPath)
	return startDaemon(dbPath, appCfg, configFile, customLog)
}

func runDaemonWorker(ctx context.Context, cancel context.CancelFunc, sigChan chan os.Signal, finalDBPath string, appCfg *config.Config, logFile string, logLevel string) {
	pidFile := daemon.PIDFilePath(finalDBPath)
	_ = daemon.WritePID(pidFile, os.Getpid())
	defer func() {
		daemon.RemovePID(pidFile)
		daemon.CleanupIPC(finalDBPath)
	}()

	loggingEnabled := logFile != "" || appCfg.IsDaemonLogEnabled()
	if !loggingEnabled {
		log.SetOutput(io.Discard)
	} else {
		log.Printf("[watui daemon] Background worker started (PID %d)\n", os.Getpid())
		if appCfg.SourcePath != "" {
			log.Printf("[watui daemon] Config loaded from %s\n", appCfg.SourcePath)
		}
		notifCfg := appCfg.GetNotificationConfig()
		log.Printf("[watui daemon] Notifications: Enabled=%t, Banner=%t, Sound=%t\n", notifCfg.Enabled, notifCfg.Banner, notifCfg.Sound)
		if notifCfg.Sound {
			log.Printf("[watui daemon] Sound file: %s\n", appCfg.ResolveSoundPath())
		}
	}

	if appCfg.GetExpireMediaHours() > 0 {
		go func() {
			n, _ := media.CleanExpiredMedia(appCfg.GetExpireMediaHours())
			if n > 0 && loggingEnabled {
				log.Printf("[watui daemon] Cleaned %d expired media files\n", n)
			}
		}()
	}

	adapter, err := whatsapp.NewAdapter(ctx, whatsapp.Config{
		DBPath:     finalDBPath,
		LogFile:    logFile,
		LogLevel:   logLevel,
		DeviceName: appCfg.GetDeviceName(),
		AppConfig:  appCfg,
	})
	if err != nil {
		if loggingEnabled {
			log.Printf("[watui daemon] Failed to initialize adapter: %v\n", err)
		}
		return
	}
	defer adapter.Disconnect()

	if !adapter.IsLoggedIn() {
		if loggingEnabled {
			log.Printf("[watui daemon] No active WhatsApp session. Pair first using 'watui'.\n")
		}
		return
	}

	// Create and start IPC server so TUI clients can attach instantaneously
	ipcServer, err := daemon.NewServer(adapter, finalDBPath)
	if err != nil {
		if loggingEnabled {
			log.Printf("[watui daemon] Failed to start IPC server: %v\n", err)
		}
	} else {
		defer ipcServer.Close()
	}

	var appCfgMu sync.RWMutex
	currentAppCfg := appCfg

	if ipcServer != nil {
		ipcServer.SetOnReloadConfig(func() error {
			appCfgMu.RLock()
			srcPath := ""
			if currentAppCfg != nil {
				srcPath = currentAppCfg.SourcePath
			}
			appCfgMu.RUnlock()

			newCfg, err := config.Load(srcPath)
			if err != nil {
				if loggingEnabled {
					log.Printf("[watui daemon] Failed to reload config from %s: %v\n", srcPath, err)
				}
				return err
			}
			appCfgMu.Lock()
			currentAppCfg = newCfg
			appCfgMu.Unlock()

			adapter.SetAppConfig(newCfg)
			if loggingEnabled {
				log.Printf("[watui daemon] Config reloaded successfully from %s\n", newCfg.SourcePath)
			}
			return nil
		})
	}

	adapter.OnMessage(func(msg domain.Message) {
		appCfgMu.RLock()
		activeCfg := currentAppCfg
		appCfgMu.RUnlock()

		if adapter.IsChatMuted(msg.ChatID) {
			return
		}
		if activeCfg.IsHidden(msg.ChatID, msg.ChatName, msg.SenderName) || activeCfg.IsMuted(msg.ChatID, msg.ChatName, msg.SenderName) {
			return
		}
		if adapter.IsChatArchived(msg.ChatID) && !msg.MentionsMe() {
			return
		}
		if msg.IsRevoke {
			return
		}
		if loggingEnabled {
			log.Printf("[watui daemon] Incoming message from %s (%s): %s\n", msg.SenderName, msg.ChatID, msg.Body)
		}
		// Silence desktop notifications and sounds while TUI client is connected!
		if ipcServer == nil || !ipcServer.HasActiveClients() {
			notify.Dispatch(activeCfg, msg)
		}
	})

	err = adapter.Connect(ctx)
	if err != nil {
		if loggingEnabled {
			log.Printf("[watui daemon] Connection failed: %v\n", err)
		}
		return
	}

	if loggingEnabled {
		log.Printf("[watui daemon] Connected to WhatsApp. Listening for incoming messages.\n")
	}

	<-sigChan
	if loggingEnabled {
		log.Printf("[watui daemon] Termination signal received. Shutting down gracefully...\n")
	}
	cancel()
	if ipcServer != nil {
		ipcServer.Close()
	}
	adapter.Disconnect()
	daemon.RemovePID(pidFile)
	daemon.CleanupIPC(finalDBPath)
	if loggingEnabled {
		log.Printf("[watui daemon] Daemon worker stopped.\n")
	}
}
