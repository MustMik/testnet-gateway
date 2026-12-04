package gateway

import (
	"net"
	"os"
	"sort"
	"strconv"
	"strings"

	"testnet-gateway/internal/config"
)

// ResolveListen turns a listen mode into concrete bind addresses.
func ResolveListen(mode string) []string {
	switch mode {
	case config.ListenLocal, "":
		return []string{"127.0.0.1"}
	case config.ListenAll:
		return []string{"0.0.0.0"}
	case config.ListenDocker:
		return append([]string{"127.0.0.1"}, dockerBridgeIPs()...)
	}
	var out []string
	for _, a := range strings.Split(mode, ",") {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		out = []string{"127.0.0.1"}
	}
	return out
}

// isDockerBridge tells whether the interface is a Linux bridge created by Docker:
// docker0, br-<network id> or a custom com.docker.network.bridge.name starting with "docker".
func isDockerBridge(name string) bool {
	if !strings.HasPrefix(name, "docker") && !strings.HasPrefix(name, "br-") {
		return false
	}
	if _, err := os.Stat("/sys/class/net/" + name + "/bridge"); err != nil {
		return name == "docker0"
	}
	return true
}

// dockerBridgeIPs returns IPv4 addresses of docker bridges.
// Containers reach the host through them (host-gateway / host.docker.internal),
// while the LAN cannot, so binding to them is safe.
func dockerBridgeIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, ifc := range ifaces {
		if isDockerBridge(ifc.Name) {
			out = append(out, ipv4Of(ifc)...)
		}
	}
	sort.Strings(out)
	return out
}

func ipv4Of(ifc net.Interface) []string {
	addrs, err := ifc.Addrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if ip4 := ipn.IP.To4(); ip4 != nil {
				out = append(out, ip4.String())
			}
		}
	}
	return out
}

// lanIPs returns IPv4 addresses of regular (non-loopback, non-docker) interfaces that are up.
func lanIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		if isDockerBridge(ifc.Name) || strings.HasPrefix(ifc.Name, "veth") {
			continue
		}
		out = append(out, ipv4Of(ifc)...)
	}
	return out
}

// Address notes (English source strings, translated by the UI).
const (
	NoteLocal  = "from this computer"
	NoteDocker = "from Docker containers"
	NoteLAN    = "from the local network"
)

// Address is one way to reach a chain port.
type Address struct {
	URL  string
	Note string
}

// reachable lists the URLs a chain port can be reached at for the given bind addresses.
func reachable(binds []string, port int) []Address {
	p := strconv.Itoa(port)
	url := func(host string) string { return "http://" + net.JoinHostPort(host, p) }
	var out []Address
	seen := map[string]bool{}
	add := func(host, note string) {
		if !seen[host] {
			seen[host] = true
			out = append(out, Address{URL: url(host), Note: note})
		}
	}
	docker := map[string]bool{}
	for _, ip := range dockerBridgeIPs() {
		docker[ip] = true
	}
	for _, b := range binds {
		switch {
		case b == "127.0.0.1" || b == "localhost":
			add("127.0.0.1", NoteLocal)
		case b == "0.0.0.0":
			add("127.0.0.1", NoteLocal)
			for _, ip := range dockerBridgeIPs() {
				add(ip, NoteDocker)
			}
			for _, ip := range lanIPs() {
				add(ip, NoteLAN)
			}
		case docker[b]:
			add(b, NoteDocker)
		default:
			add(b, "")
		}
	}
	return out
}
