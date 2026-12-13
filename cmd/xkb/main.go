package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/xpier/xkb/internal/cli"
	"github.com/xpier/xkb/internal/config"
	"github.com/xpier/xkb/internal/engine"
	"github.com/xpier/xkb/internal/mcp"
	"github.com/xpier/xkb/internal/server"
	"github.com/xpier/xkb/internal/store"
	"github.com/xpier/xkb/internal/tui"
	"github.com/xpier/xkb/internal/version"
	"github.com/xpier/xkb/internal/xissue"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "xkb:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()

	if len(args) == 0 {
		return runTUI(st, cfg)
	}
	client := xissue.New(cfg.XIssueURL, cfg.XIssueToken, cfg.XIssueDataDir)
	eng := engine.New(st, client, cfg)
	ctx := context.Background()

	switch args[0] {
	case "daemon":
		lock, err := engine.AcquireLock(engineLockPath())
		if errors.Is(err, engine.ErrLocked) {
			holder := engine.ReadLockHolder(engineLockPath())
			if holder != "" {
				return fmt.Errorf("engine.lock 已被占用 (%s)：已有 daemon 或 TUI 在运行", holder)
			}
			return fmt.Errorf("engine.lock 已被占用：已有 daemon 或 TUI 在运行")
		}
		if err != nil {
			return err
		}
		defer lock.Close()
		sctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		fmt.Println("xkb daemon running; db:", cfg.DBPath)
		startAutoUpdate(sctx, cfg)
		eng.Run(sctx)
		return nil
	case "spec", "add", "ready", "list", "show", "retry", "reopen", "archive", "delete", "logs", "cancel", "memory", "rsi":
		return cli.Run(ctx, st, eng, args, os.Stdout)
	case "skill", "skills":
		if len(args) > 1 {
			switch args[1] {
			case "list", "approve", "retire", "delete":
				return cli.Run(ctx, st, eng, args, os.Stdout)
			}
		}
		return cmdSkill(args[1:])
	case "server":
		return cmdServer(ctx, cfg, eng, args[1:])
	case "service":
		return cmdService(cfg, args[1:])
	case "version", "--version", "-version":
		fmt.Printf("xkb %s (%s/%s)\n", version.Version, runtime.GOOS, runtime.GOARCH)
		return nil
	case "update":
		return cmdUpdate(args[1:])
	case "mcp":
		return cmdMCP(ctx, st, cfg, args[1:])
	default:
		return fmt.Errorf("unknown command %q (want daemon, server, service, spec, add, ready, list, show, retry, reopen, archive, delete, logs, cancel, memory, skill, mcp, update, version)", args[0])
	}
}

func engineLockPath() string {
	return filepath.Join(config.Home(), "engine.lock")
}

func runTUI(st *store.Store, cfg *config.Config) error {
	lock, err := engine.AcquireLock(engineLockPath())
	if err != nil && !errors.Is(err, engine.ErrLocked) {
		return err
	}
	defer lock.Close()

	var eng *engine.Engine
	if lock != nil {
		client := xissue.New(cfg.XIssueURL, cfg.XIssueToken, cfg.XIssueDataDir)
		eng = engine.New(st, client, cfg)
		eng.Log = nil // stderr output would corrupt the alt screen; events show in the header.
	}
	m := tui.New(st, eng, cfg)
	m.SetCommand(func(ctx context.Context, args []string) (string, error) {
		var buf bytes.Buffer
		err := cli.Run(ctx, st, eng, args, &buf)
		return buf.String(), err
	})
	if lock == nil {
		m.SetReadOnly(true)
		m.SetMessage("daemon 正在运行：TUI 只读，不参与调度/验收")
	}
	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err = p.Run()
	return err
}

// cmdServer takes the engine lock, runs the scheduler, and serves it over HTTP
// until a signal cancels ctx.
func cmdServer(ctx context.Context, cfg *config.Config, eng *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("server", flag.ExitOnError)
	port := fs.Int("port", cfg.ServerPort, "loopback HTTP port")
	fs.Parse(args)
	cfg.ServerPort = *port

	lock, err := engine.AcquireLock(engineLockPath())
	if errors.Is(err, engine.ErrLocked) {
		return fmt.Errorf("engine.lock 已被占用：已有 daemon、server 或 TUI 在运行")
	}
	if err != nil {
		return err
	}
	defer lock.Close()

	sctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	startAutoUpdate(sctx, cfg)

	srv := server.New(eng)
	ln, err := srv.Listen()
	if err != nil {
		return err
	}
	fmt.Printf("xkb server listening on http://%s; db: %s\n", ln.Addr(), cfg.DBPath)
	return serve(sctx, eng, srv, ln)
}

// engineShutdownTimeout bounds how long shutdown waits for the scheduler to
// finish an in-flight cycle.
const engineShutdownTimeout = 5 * time.Second

// serve runs the scheduler alongside the HTTP server; both stop when ctx is
// cancelled, and it returns only once the scheduler goroutine has exited.
func serve(ctx context.Context, eng *engine.Engine, srv *server.Server, ln net.Listener) error {
	engineDone := make(chan struct{})
	go func() {
		defer close(engineDone)
		eng.Run(ctx)
	}()
	err := srv.Serve(ctx, ln)
	select {
	case <-engineDone:
	case <-time.After(engineShutdownTimeout):
	}
	return err
}

func cmdMCP(ctx context.Context, st *store.Store, cfg *config.Config, args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	install := fs.Bool("install", false, "register xkb mcp in local agent configs")
	fs.Parse(args)
	if *install {
		paths, err := mcp.Install()
		for _, p := range paths {
			fmt.Println("registered:", p)
		}
		return err
	}
	return mcp.New(st, cfg).Serve(ctx, os.Stdin, os.Stdout)
}

// cmdSkill installs the built-in skills into omp, opencode, and devin; those
// are the only supported agents, so there is no flag to pick one.
func cmdSkill(args []string) error {
	if len(args) == 0 || args[0] != "install" {
		return fmt.Errorf("usage: xkb skill install (supported agents: omp, opencode, devin)")
	}
	paths, err := mcp.InstallSkills()
	for _, p := range paths {
		fmt.Println("registered:", p)
	}
	return err
}
