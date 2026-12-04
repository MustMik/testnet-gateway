// Command testnet-gatewayd runs the gateway without a GUI (for servers or systemd).
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"testnet-gateway/internal/config"
	"testnet-gateway/internal/gateway"
	"testnet-gateway/internal/i18n"
	"testnet-gateway/internal/version"
)

func main() {
	cfgPath := flag.String("config", config.DefaultPath(), "path to config.yaml")
	statusEvery := flag.Duration("status", 0, "print chain status every interval (0 = only at start)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version.Name, version.Version)
		return
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	i18n.Set(cfg.General().Language)
	m := gateway.New(cfg)
	m.StartAll()
	log.Printf("%s %s, config: %s, listening on: %v", version.Name, version.Version, cfg.Path(), m.Binds())

	time.Sleep(5 * time.Second)
	printStatus(m)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	var tick <-chan time.Time
	if *statusEvery > 0 {
		t := time.NewTicker(*statusEvery)
		defer t.Stop()
		tick = t.C
	}
	for {
		select {
		case <-sig:
			log.Print("stopping")
			m.StopAll()
			return
		case <-tick:
			printStatus(m)
		}
	}
}

func printStatus(m *gateway.Manager) {
	fmt.Printf("%-6s %-24s %-28s %-12s %s\n", "CHAIN", "URL", "NETWORK", "HEIGHT", "STATE")
	for _, st := range m.Snapshot() {
		state := "ok"
		switch {
		case !st.Config.Enabled:
			state = "disabled"
		case st.StartErr != "":
			state = "error: " + st.StartErr
		case st.HeightErr != "":
			state = "upstream error: " + st.HeightErr
		case st.HeightAt.IsZero():
			state = "waiting"
		}
		fmt.Printf("%-6s %-24s %-28s %-12d %s\n", st.Chain.Ticker, st.URL, st.Variant.Title, st.Height, state)
	}
}
