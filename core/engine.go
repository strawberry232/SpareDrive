package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
)

type Options struct {
	Directory      string
	FilesDirectory string
	Password       string
	LANAddress     string
	PublicAddress  string
	Thumbnail      func(source, dest string, video bool) bool
	TrashDays      int
}

type Engine struct {
	store           *store
	password        [32]byte
	secret          []byte
	thumbnail       func(string, string, bool) bool
	thumbnailSlots  chan struct{}
	workSlots       chan struct{}
	archiveSlots    chan struct{}
	servers         []*http.Server
	direct          *directServer
	addresses       []string
	publicURL       atomic.Value
	frpProxyKey     atomic.Pointer[[sha256.Size]byte]
	guard           atomic.Bool
	up              atomic.Int64
	down            atomic.Int64
	mu              sync.Mutex
	active          int
	transfers       int
	leases          map[string]time.Time
	last            time.Time
	draining        bool
	closed          bool
	requests        sync.WaitGroup
	clients         map[string]*client
	ownerDigest     [sha256.Size]byte
	ownerExpires    time.Time
	stopMaintenance chan struct{}
	maintenanceDone chan struct{}
}

type client struct {
	last      time.Time
	logins    int
	shares    int
	downloads int
	rate      *rate.Limiter
}

func Start(o Options) (*Engine, error) {
	if len(o.Password) < 12 || o.Directory == "" {
		return nil, errors.New("需要存储目录和至少 12 位的管理员口令")
	}
	if o.TrashDays != 0 && o.TrashDays != 7 && o.TrashDays != 30 {
		return nil, errors.New("回收站保留期只能为手动、7 天或 30 天")
	}
	s, err := openStoreAt(o.Directory, o.FilesDirectory)
	if err != nil {
		return nil, err
	}
	s.trashRetention = time.Duration(o.TrashDays) * 24 * time.Hour
	if err := s.clean(); err != nil {
		s.close()
		return nil, err
	}
	e := &Engine{
		store: s, password: sha256.Sum256([]byte(o.Password)), secret: []byte(token(32)), thumbnail: o.Thumbnail,
		thumbnailSlots: make(chan struct{}, 1), workSlots: make(chan struct{}, 6), archiveSlots: make(chan struct{}, 2), last: time.Now(),
		leases: map[string]time.Time{}, clients: map[string]*client{},
	}
	var listeners []net.Listener
	for _, address := range []string{o.LANAddress, o.PublicAddress} {
		listener, err := net.Listen("tcp4", address)
		if err != nil {
			for _, l := range listeners {
				l.Close()
			}
			s.close()
			return nil, err
		}
		listeners = append(listeners, listener)
		e.addresses = append(e.addresses, listener.Addr().String())
	}
	for index, l := range listeners {
		public := index == 1
		server := newServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { e.serve(w, r, public, public) }))
		e.servers = append(e.servers, server)
		go server.Serve(l)
	}
	if s.trashRetention > 0 {
		e.stopMaintenance, e.maintenanceDone = make(chan struct{}), make(chan struct{})
		go e.maintainTrash()
	}
	return e, nil
}

func newServer(handler http.Handler) *http.Server {
	return &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 45 * time.Second, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 16 << 10}
}

func (e *Engine) Addresses() (string, string) { return e.addresses[0], e.addresses[1] }

func (e *Engine) SetFRPProxyKey(key string) {
	if key == "" {
		e.frpProxyKey.Store(nil)
		return
	}
	digest := sha256.Sum256([]byte(key))
	e.frpProxyKey.Store(&digest)
}

type Status struct {
	Active         int
	Transfers      int
	PendingUploads int
	IdleSeconds    int64
	UpBytes        int64
	DownBytes      int64
	Draining       bool
	Guard          bool
}

func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	return Status{e.active, e.transfers, e.pending(), int64(time.Since(e.last).Seconds()), e.up.Load(), e.down.Load(), e.draining, e.guard.Load()}
}

func (e *Engine) StatusJSON() string {
	data, _ := json.Marshal(e.Status())
	return string(data)
}

func (e *Engine) SetProtection(guard bool) { e.guard.Store(guard) }

func (e *Engine) SetPublicURL(url string) { e.publicURL.Store(url) }

func (e *Engine) Drain() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.draining = true
}

func (e *Engine) Stop() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	e.mu.Unlock()
	if e.stopMaintenance != nil {
		close(e.stopMaintenance)
		<-e.maintenanceDone
	}
	e.StopDirect()
	for _, server := range e.servers {
		server.Close()
	}
	e.requests.Wait()
	e.store.clean()
	e.store.close()
}

func (e *Engine) maintainTrash() {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	defer close(e.maintenanceDone)
	for {
		select {
		case <-e.stopMaintenance:
			return
		case <-ticker.C:
			e.store.mu.Lock()
			e.store.cleanTrash()
			e.store.mu.Unlock()
		}
	}
}

func (e *Engine) pending() int {
	for id, until := range e.leases {
		if time.Now().After(until) {
			delete(e.leases, id)
		}
	}
	return len(e.leases)
}

func (e *Engine) touchUpload(id string, done bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if done {
		delete(e.leases, id)
	} else {
		e.leases[id] = time.Now().Add(45 * time.Second)
	}
}

func (e *Engine) serving(w http.ResponseWriter, r *http.Request) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pending()
	continuation := r.URL.Path == "/api/upload" && !e.leases[r.URL.Query().Get("id")].IsZero()
	if e.closed || e.draining && !continuation {
		fail(w, problem{503, "服务正在停机，当前传输完成后关闭"})
		return false
	}
	e.requests.Add(1)
	e.active++
	e.last = time.Now()
	return true
}

func (e *Engine) endRequest() {
	e.mu.Lock()
	e.active--
	e.last = time.Now()
	e.mu.Unlock()
	e.requests.Done()
}

func (e *Engine) transfer() func() {
	e.mu.Lock()
	e.transfers++
	e.mu.Unlock()
	return func() {
		e.mu.Lock()
		e.transfers--
		e.mu.Unlock()
	}
}

func (e *Engine) clientLocked(r *http.Request, public bool) *client {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip, err := netip.ParseAddr(host)
	if public && ip.IsLoopback() {
		if cf, err := netip.ParseAddr(r.Header.Get("CF-Connecting-IP")); err == nil {
			ip = cf
		}
	}
	key := host
	if err == nil {
		key = ip.Unmap().String()
	}
	now := time.Now()
	if len(e.clients) >= 1024 {
		for key, c := range e.clients {
			if c.downloads == 0 && now.Sub(c.last) > 10*time.Minute {
				delete(e.clients, key)
			}
		}
	}
	c := e.clients[key]
	if c == nil {
		if len(e.clients) >= 1024 {
			return nil
		}
		c = &client{rate: rate.NewLimiter(3<<20, 256<<10)}
		e.clients[key] = c
	}
	if now.Sub(c.last) > 10*time.Minute {
		c.logins, c.shares = 0, 0
	}
	c.last = now
	return c
}

func (e *Engine) downloadGate(r *http.Request, public, guest bool) (*rate.Limiter, func(), bool) {
	if !guest || r.Method == http.MethodHead {
		return nil, func() {}, true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	client := e.clientLocked(r, public)
	if client == nil || client.downloads >= 2 {
		return nil, nil, false
	}
	client.downloads++
	return client.rate, func() {
		e.mu.Lock()
		client.downloads--
		client.last = time.Now()
		e.mu.Unlock()
	}, true
}

type fileWriter struct {
	http.ResponseWriter
	ctx     context.Context
	guard   *atomic.Bool
	bytes   *atomic.Int64
	limit   *rate.Limiter
	thermal *rate.Limiter
}

func (w *fileWriter) Write(data []byte) (int, error) {
	total := 0
	for len(data) != 0 {
		size := min(len(data), 256<<10)
		if w.limit != nil {
			if err := w.limit.WaitN(w.ctx, size); err != nil {
				return total, err
			}
		}
		if w.guard.Load() {
			if err := w.thermal.WaitN(w.ctx, size); err != nil {
				return total, err
			}
		}
		controller := http.NewResponseController(w.ResponseWriter)
		controller.SetWriteDeadline(time.Now().Add(45 * time.Second))
		n, err := w.ResponseWriter.Write(data[:size])
		w.bytes.Add(int64(n))
		total += n
		if err != nil {
			return total, err
		}
		if n != size {
			return total, io.ErrShortWrite
		}
		data = data[size:]
	}
	return total, nil
}

func (e *Engine) writer(w http.ResponseWriter, r *http.Request, limit *rate.Limiter) http.ResponseWriter {
	return &fileWriter{w, r.Context(), &e.guard, &e.down, limit, rate.NewLimiter(512<<10, 256<<10)}
}
