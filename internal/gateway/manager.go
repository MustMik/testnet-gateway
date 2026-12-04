// Package gateway runs one local HTTP server per chain and collects their statistics.
package gateway

import (
	"testnet-gateway/internal/i18n"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"testnet-gateway/internal/btc"
	"testnet-gateway/internal/cardano"
	"testnet-gateway/internal/chains"
	"testnet-gateway/internal/config"
	"testnet-gateway/internal/proxy"
	"testnet-gateway/internal/reqlog"
)

const (
	// Keyless access to providers that need a key is a few requests per minute,
	// so the status poll must not eat that quota.
	pollIntervalNoKey = 5 * time.Minute
	logSize           = 300
)

// Handler serves a chain's protocol and can report the chain height.
type Handler interface {
	http.Handler
	Height(ctx context.Context) (int64, error)
}

// LogEntry is one served request.
type LogEntry struct {
	At       time.Time
	Method   string
	Status   int
	Duration time.Duration
	Upstream string
	Err      string
}

// Status is a snapshot of one chain for the UI.
type Status struct {
	Chain        chains.Chain
	Config       config.ChainConfig
	Variant      chains.Variant
	Running      bool
	StartErr     string
	Height       int64
	HeightAt     time.Time
	HeightErr    string
	Requests     uint64
	Errors       uint64
	LastUpstream string
	Upstreams    []string
	// URL is the main (local) address; Addresses lists every way to reach the port.
	URL       string
	Addresses []Address
}

// Healthy tells whether the chain is running and its upstream answered recently.
func (s Status) Healthy() bool {
	return s.Running && s.HeightErr == "" && !s.HeightAt.IsZero()
}

type service struct {
	chain   chains.Chain
	cfg     config.ChainConfig
	variant chains.Variant
	handler Handler
	srv     *http.Server
	cancel  context.CancelFunc
	kick    chan struct{}
	binds   []string

	mu           sync.Mutex
	running      bool
	startErr     string
	height       int64
	heightAt     time.Time
	heightErr    string
	requests     uint64
	errors       uint64
	lastUpstream string
	logs         []LogEntry
	logPos       int
}

// Manager owns all chain services.
type Manager struct {
	cfg *config.Config

	mu       sync.Mutex
	services map[string]*service
	onChange func()
}

// New creates a manager; call StartAll to open the ports.
func New(cfg *config.Config) *Manager {
	return &Manager{cfg: cfg, services: map[string]*service{}}
}

// Config returns the configuration the manager works with.
func (m *Manager) Config() *config.Config { return m.cfg }

// OnChange registers a callback invoked (from any goroutine) when statuses change.
func (m *Manager) OnChange(fn func()) {
	m.mu.Lock()
	m.onChange = fn
	m.mu.Unlock()
}

func (m *Manager) notify() {
	m.mu.Lock()
	fn := m.onChange
	m.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// StartAll starts every chain according to the configuration.
func (m *Manager) StartAll() {
	for _, ch := range chains.All() {
		m.restart(ch, m.cfg.Chain(ch.ID))
	}
	m.notify()
}

// StopAll stops every chain server.
func (m *Manager) StopAll() {
	m.mu.Lock()
	svcs := make([]*service, 0, len(m.services))
	for _, s := range m.services {
		svcs = append(svcs, s)
	}
	m.mu.Unlock()
	for _, s := range svcs {
		s.stop()
	}
}

// Apply saves new settings for a chain and restarts it.
func (m *Manager) Apply(id string, cc config.ChainConfig) error {
	ch, ok := chains.Get(id)
	if !ok {
		return errors.New(i18n.T("unknown chain %s", id))
	}
	if cc.Port < 1 || cc.Port > 65535 {
		return errors.New(i18n.T("invalid port %d", cc.Port))
	}
	for _, other := range chains.All() {
		if other.ID != id {
			oc := m.cfg.Chain(other.ID)
			if oc.Enabled && cc.Enabled && oc.Port == cc.Port {
				return errors.New(i18n.T("port %d is already used by %s", cc.Port, other.Name))
			}
		}
	}
	if err := m.cfg.SetChain(id, cc); err != nil {
		return fmt.Errorf(i18n.T("could not save settings: %w"), err)
	}
	m.restart(ch, cc)
	m.notify()
	s := m.service(id)
	if s != nil {
		s.mu.Lock()
		err := s.startErr
		s.mu.Unlock()
		if err != "" {
			return errors.New(err)
		}
	}
	return nil
}

// Refresh re-polls the height of a chain immediately.
func (m *Manager) Refresh(id string) {
	if s := m.service(id); s != nil {
		go func() {
			s.poll(context.Background())
			m.notify()
		}()
	}
}

func (m *Manager) service(id string) *service {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.services[id]
}

func (m *Manager) restart(ch chains.Chain, cc config.ChainConfig) {
	m.mu.Lock()
	old := m.services[ch.ID]
	m.mu.Unlock()
	if old != nil {
		old.stop()
	}

	s := &service{chain: ch, cfg: cc, variant: ch.Variant(cc.Variant), logs: make([]LogEntry, 0, logSize)}
	// Publish only after the service is fully set up, so readers never see a half-built one.
	defer func() {
		m.mu.Lock()
		m.services[ch.ID] = s
		m.mu.Unlock()
	}()
	if !cc.Enabled {
		return
	}

	h, err := buildHandler(ch, s.variant, cc)
	if err != nil {
		s.startErr = err.Error()
		return
	}
	s.handler = h

	binds := ResolveListen(m.cfg.ListenMode())
	var listeners []net.Listener
	for _, b := range binds {
		addr := net.JoinHostPort(b, strconv.Itoa(cc.Port))
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			for _, l := range listeners {
				l.Close()
			}
			s.startErr = i18n.T("could not open %s: %v", addr, err)
			if c, ok := h.(interface{ Close() }); ok {
				c.Close()
			}
			return
		}
		listeners = append(listeners, ln)
	}
	s.binds = binds
	s.srv = &http.Server{
		Handler:           s.wrap(h, m.notify),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	s.running = true
	for _, ln := range listeners {
		go func(ln net.Listener) {
			if err := s.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("%s: server on %s stopped: %v", ch.ID, ln.Addr(), err)
				s.mu.Lock()
				s.running = false
				s.startErr = err.Error()
				s.mu.Unlock()
				m.notify()
			}
		}(ln)
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.kick = make(chan struct{}, 1)
	go func() {
		for {
			s.poll(ctx)
			m.notify()
			t := time.NewTimer(m.pollInterval(s))
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-s.kick:
				t.Stop()
			case <-t.C:
			}
		}
	}()
}

// pollInterval returns how often the chain height is checked.
func (m *Manager) pollInterval(s *service) time.Duration {
	d := m.cfg.PollInterval()
	if s.variant.NeedsKey && s.cfg.APIKey == "" && d < pollIntervalNoKey {
		d = pollIntervalNoKey
	}
	return d
}

// RestartAll re-opens every chain port (after listen mode or bulk changes).
func (m *Manager) RestartAll() {
	m.StartAll()
}

// SetAllEnabled switches every chain on or off and restarts them.
func (m *Manager) SetAllEnabled(on bool) error {
	if err := m.cfg.SetAllEnabled(on); err != nil {
		return err
	}
	m.RestartAll()
	return nil
}

// ResetChains restores factory settings of every chain and restarts them.
func (m *Manager) ResetChains() error {
	if err := m.cfg.ResetChains(); err != nil {
		return err
	}
	m.RestartAll()
	return nil
}

// ClearStats resets request counters and logs of every chain.
func (m *Manager) ClearStats() {
	m.mu.Lock()
	svcs := make([]*service, 0, len(m.services))
	for _, s := range m.services {
		svcs = append(svcs, s)
	}
	m.mu.Unlock()
	for _, s := range svcs {
		s.mu.Lock()
		s.requests, s.errors, s.logs, s.logPos = 0, 0, s.logs[:0], 0
		s.mu.Unlock()
	}
	m.notify()
}

// KickPolls makes every chain re-check its height now (and pick up a new poll interval).
func (m *Manager) KickPolls() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.services {
		if s.kick != nil {
			select {
			case s.kick <- struct{}{}:
			default:
			}
		}
	}
}

// Binds returns the addresses the chain ports are currently bound to.
func (m *Manager) Binds() []string {
	return ResolveListen(m.cfg.ListenMode())
}

func buildHandler(ch chains.Chain, v chains.Variant, cc config.ChainConfig) (Handler, error) {
	ups := cc.Upstreams
	if len(ups) == 0 {
		ups = v.Upstreams
	}
	rps := cc.RPS
	if rps <= 0 {
		rps = v.RPS
	}
	if cc.APIKey != "" && v.KeyPrefix != "" && !strings.HasPrefix(cc.APIKey, v.KeyPrefix) {
		cc.APIKey = v.KeyPrefix + cc.APIKey
	}
	if ch.Kind == chains.KindCardano && v.Backend == chains.BackendKoios {
		return cardano.NewKoios(ups, rps, v.KeyHeader, cc.APIKey, v.Network)
	}
	if ch.Kind == chains.KindBitcoin {
		switch v.Backend {
		case chains.BackendEsplora:
			return btc.NewEsplora(v.Bitcoin, ups, rps)
		default:
			return btc.NewRPCProxy(ups, rps, v.KeyHeader, cc.APIKey)
		}
	}
	return proxy.New(ch, v, cc.Upstreams, cc.RPS, cc.APIKey)
}

func (s *service) stop() {
	if s.cancel != nil {
		s.cancel()
	}
	if s.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.srv.Shutdown(ctx)
		cancel()
	}
	if c, ok := s.handler.(interface{ Close() }); ok {
		c.Close()
	}
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
}

func (s *service) poll(ctx context.Context) {
	if s.handler == nil {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pctx, _ = reqlog.With(pctx)
	h, err := s.handler.Height(pctx)
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.heightErr = err.Error()
		return
	}
	s.height, s.heightAt, s.heightErr = h, time.Now(), ""
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

func (s *service) wrap(h http.Handler, notify func()) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ctx, info := reqlog.With(r.Context())
		rec := &statusRecorder{ResponseWriter: w}
		h.ServeHTTP(rec, r.WithContext(ctx))
		method, up, errMsg := info.Values()
		if method == "" {
			method = r.Method + " " + r.URL.Path
		}
		entry := LogEntry{At: start, Method: method, Status: rec.status, Duration: time.Since(start), Upstream: up, Err: errMsg}
		s.mu.Lock()
		s.requests++
		if errMsg != "" || rec.status >= 400 {
			s.errors++
		}
		if up != "" {
			s.lastUpstream = up
		}
		if len(s.logs) < logSize {
			s.logs = append(s.logs, entry)
		} else {
			s.logs[s.logPos] = entry
			s.logPos = (s.logPos + 1) % logSize
		}
		s.mu.Unlock()
		notify()
	})
}

// Snapshot returns the status of every chain in catalog order.
func (m *Manager) Snapshot() []Status {
	out := make([]Status, 0, len(chains.All()))
	for _, ch := range chains.All() {
		s := m.service(ch.ID)
		if s == nil {
			cc := m.cfg.Chain(ch.ID)
			out = append(out, Status{Chain: ch, Config: cc, Variant: ch.Variant(cc.Variant)})
			continue
		}
		out = append(out, s.status())
	}
	return out
}

// Get returns the status of one chain.
func (m *Manager) Get(id string) (Status, bool) {
	for _, st := range m.Snapshot() {
		if st.Chain.ID == id {
			return st, true
		}
	}
	return Status{}, false
}

func (s *service) status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	ups := s.cfg.Upstreams
	if len(ups) == 0 {
		ups = s.variant.Upstreams
	}
	addrs := reachable(s.binds, s.cfg.Port)
	url := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(s.cfg.Port))
	if len(addrs) > 0 {
		url = addrs[0].URL
	}
	return Status{
		Chain:        s.chain,
		Config:       s.cfg,
		Variant:      s.variant,
		Running:      s.running,
		StartErr:     s.startErr,
		Height:       s.height,
		HeightAt:     s.heightAt,
		HeightErr:    s.heightErr,
		Requests:     s.requests,
		Errors:       s.errors,
		LastUpstream: s.lastUpstream,
		Upstreams:    append([]string(nil), ups...),
		URL:          url,
		Addresses:    addrs,
	}
}

// Logs returns recent requests of a chain, newest first.
func (m *Manager) Logs(id string) []LogEntry {
	s := m.service(id)
	if s == nil {
		return nil
	}
	s.mu.Lock()
	out := make([]LogEntry, len(s.logs))
	copy(out, s.logs)
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}
