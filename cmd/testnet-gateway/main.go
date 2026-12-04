// Command testnet-gateway is the desktop application: local ports that look like
// testnet nodes, a main window, a mini panel and a tray icon.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"testnet-gateway/internal/config"
	"testnet-gateway/internal/gateway"
	"testnet-gateway/internal/i18n"
	"testnet-gateway/internal/ui"
	"testnet-gateway/internal/update"
	"testnet-gateway/internal/version"
)

func main() {
	cfgPath := flag.String("config", config.DefaultPath(), "path to config.yaml")
	hidden := flag.Bool("hidden", false, "start in the tray without opening the main window")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version.Name, version.Version)
		return
	}

	logPath := setupLog()

	sock := socketPath()
	if notifyRunning(sock) {
		log.Print("already running: asked the running instance to show its window")
		return
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	// Set the language before Fyne starts: its built-in dialogs read the locale from the environment once.
	lang := i18n.Normalize(cfg.General().Language)
	i18n.Set(lang)
	os.Setenv("LANGUAGE", lang)

	showReq := make(chan struct{}, 1)
	ln := listenSingleInstance(sock, showReq)
	if ln != nil {
		defer func() {
			ln.Close()
			os.Remove(sock)
		}()
	}

	m := gateway.New(cfg)
	m.StartAll()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		m.StopAll()
		if ln != nil {
			ln.Close()
			os.Remove(sock)
		}
		os.Exit(0)
	}()

	// restart replaces the process; preferInstalled starts the packaged binary (after an update).
	restart := func(preferInstalled bool) {
		m.StopAll()
		if ln != nil {
			ln.Close()
			os.Remove(sock)
		}
		exe, _ := os.Executable()
		if preferInstalled {
			if _, err := os.Stat(update.InstalledBinary); err == nil {
				exe = update.InstalledBinary
			}
		}
		args := []string{exe}
		for _, a := range os.Args[1:] {
			if a != "-hidden" && a != "--hidden" {
				args = append(args, a)
			}
		}
		log.Printf("restarting: %v", args)
		if err := syscall.Exec(exe, args, os.Environ()); err != nil {
			log.Printf("restart failed: %v", err)
			os.Exit(1)
		}
	}

	ui.Run(m, ui.Options{StartHidden: *hidden || cfg.StartHidden, ShowRequest: showReq, LogPath: logPath, Restart: restart})
	m.StopAll()
}

func stateDir() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "testnet-gateway")
	}
	return filepath.Join(os.Getenv("HOME"), ".local", "state", "testnet-gateway")
}

func setupLog() string {
	dir := stateDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	path := filepath.Join(dir, "gateway.log")
	// Keep the log small: start a new file when the old one grows past 5 MB.
	if fi, err := os.Stat(path); err == nil && fi.Size() > 5<<20 {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return ""
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	return path
}

func socketPath() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "testnet-gateway.sock")
}

// notifyRunning asks an already running instance to show its window.
func notifyRunning(sock string) bool {
	conn, err := net.Dial("unix", sock)
	if err != nil {
		return false
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("show\n"))
	return true
}

func listenSingleInstance(sock string, showReq chan<- struct{}) net.Listener {
	ln, err := net.Listen("unix", sock)
	if err != nil {
		// A stale socket from a crashed instance: nobody answered notifyRunning, so remove it.
		if errors.Is(err, syscall.EADDRINUSE) {
			_ = os.Remove(sock)
			ln, err = net.Listen("unix", sock)
		}
		if err != nil {
			log.Printf("single instance socket: %v", err)
			return nil
		}
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conn.Close()
			select {
			case showReq <- struct{}{}:
			default:
			}
		}
	}()
	return ln
}
