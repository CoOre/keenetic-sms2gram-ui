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
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"sms2gram-ui/internal/auth"
	"sms2gram-ui/internal/release"
	"sms2gram-ui/web"
)

var version = "dev"
var commit = "local"
var date = ""
var repo = "CoOre/keenetic-sms2gram-ui"

type app struct {
	directoryReady              bool // protected by configMu during HTTP requests
	opt, iface, rciURL          string
	client                      *http.Client
	configMu, cacheMu, updateMu sync.Mutex
	cache                       map[string]observation
	sampled, cpmsAt             time.Time
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

var stable = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// Release tags consist of three unsigned SemVer components. A local
// development build can always be replaced by a published stable build.
func newerRelease(current, latest string) bool {
	current = strings.TrimPrefix(current, "v")
	if !stable.MatchString(current) {
		return true
	}
	have, want := strings.Split(current, "."), strings.Split(latest, ".")
	for i := range have {
		if len(want[i]) != len(have[i]) {
			return len(want[i]) > len(have[i])
		}
		if want[i] != have[i] {
			return want[i] > have[i]
		}
	}
	return false
}

func (a *app) updates(w http.ResponseWriter, r *http.Request) {
	g := release.Github{HTTP: &http.Client{Timeout: 2 * time.Minute}, Repo: repo, DestBin: filepath.Join(a.opt, "bin/sms2gram-ui.next")}
	if runtime.GOARCH != "arm64" && r.Method == "POST" {
		http.Error(w, "Обновление доступно на роутере arm64", http.StatusConflict)
		return
	}
	asset, e := g.ResolveLatest(r.Context(), "", "arm64")
	if e != nil || !stable.MatchString(asset.Version) {
		http.Error(w, "Стабильный релиз недоступен", http.StatusServiceUnavailable)
		return
	}
	tag := "v" + asset.Version
	if r.Method == "GET" {
		reply(w, map[string]any{"version": version, "latest": tag, "notes": asset.Notes, "available": newerRelease(version, asset.Version)})
		return
	}
	var v struct{ Version string }
	if !readBody(w, r, &v) {
		return
	}
	if v.Version != tag || !newerRelease(version, asset.Version) {
		http.Error(w, "Обновите список версий", http.StatusConflict)
		return
	}
	if !a.updateMu.TryLock() {
		http.Error(w, "Обновление уже выполняется", http.StatusConflict)
		return
	}
	defer a.updateMu.Unlock()
	lock := "/tmp/sms2gram-ui.update"
	if e = os.Mkdir(lock, 0700); e != nil {
		http.Error(w, "Обновление уже запущено", http.StatusConflict)
		return
	}
	if e = g.Install(r.Context(), asset); e == nil {
		cmd := exec.Command(filepath.Join(a.opt, "etc/init.d/S99sms2gram-ui"), "apply", tag)
		e = cmd.Start()
		if e == nil {
			go func() { _ = cmd.Wait() }()
		}
	}
	if e != nil {
		_ = os.Remove(lock)
		http.Error(w, "Не удалось установить обновление", http.StatusBadGateway)
		return
	}
	w.WriteHeader(202)
}
func (a *app) routes(au *auth.Authenticator) http.Handler {
	mux := http.NewServeMux()
	var credentials sync.Mutex
	protected := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, au.RequireAuth(au.RequireCSRF(h))) }
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprintln(w, version) })
	mux.HandleFunc("GET /api/auth/status", au.AuthStatus)
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		credentials.Lock()
		defer credentials.Unlock()
		au.Login(w, r)
	})
	mux.HandleFunc("POST /api/password", func(w http.ResponseWriter, r *http.Request) {
		credentials.Lock()
		defer credentials.Unlock()
		if au.PasswordSet() {
			au.RequireAuth(au.RequireCSRF(http.HandlerFunc(au.SetPassword))).ServeHTTP(w, r)
			return
		}
		au.SetPassword(w, r)
	})
	protected("POST /api/logout", au.Logout)
	protected("GET /api/session", func(w http.ResponseWriter, r *http.Request) { reply(w, map[string]string{"version": version}) })
	protected("GET /api/scripts", a.scriptCatalog)
	protected("GET /api/scripts/{id}", a.scriptAPI)
	protected("POST /api/scripts/{id}/{action}", a.scriptAPI)
	protected("GET /api/commands", a.commands)
	protected("PUT /api/commands", a.commands)
	protected("GET /api/reboot", a.rebootAPI)
	protected("PUT /api/reboot", a.rebootAPI)
	protected("GET /api/commands/log", a.commandLog)
	protected("GET /api/trusted-numbers", a.trustedNumbers)
	protected("PUT /api/trusted-numbers", a.trustedNumbers)
	protected("GET /api/overview", a.overview)
	protected("GET /api/messages", a.messages)
	protected("GET /api/messages/{id}", a.messages)
	protected("GET /api/forwarding", a.settings)
	protected("PUT /api/forwarding", a.settings)
	protected("POST /api/test", a.testChannel)
	protected("GET /api/diagnostics", a.diagnostics)
	protected("GET /api/update", a.updates)
	protected("POST /api/update", a.updates)
	assets, _ := web.Static()
	mux.Handle("GET /", http.FileServerFS(assets))
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
			if r.Method != "GET" && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				http.Error(w, "JSON required", http.StatusUnsupportedMediaType)
				return
			}
		}
		mux.ServeHTTP(w, r)
	}))
}
func main() {
	listen := flag.String("listen", "http://127.0.0.1:9444", "http://IP:port or https://IP:port (legacy IP:port uses HTTPS)")
	opt := flag.String("opt", "/opt", "Entware root")
	iface := flag.String("interface", "UsbLte0", "LTE interface")
	forward := flag.Bool("forward-sms", false, "queue an outgoing SMS from stdin")
	retry := flag.Bool("retry-sms", false, "retry queued outgoing SMS")
	event := flag.String("sms-event", "", "handle incoming NDMS message id")
	info := flag.Bool("version", false, "print build version")
	flag.Parse()
	if *info {
		fmt.Println(version, commit, date)
		return
	}
	// Older init scripts pass a bare address and verify updates over HTTPS.
	scheme, addr, explicit := strings.Cut(*listen, "://")
	if !explicit {
		scheme, addr = "https", *listen
	}
	if scheme != "http" && scheme != "https" {
		log.Fatal("укажите HTTP или HTTPS для адреса панели")
	}
	host, _, e := net.SplitHostPort(addr)
	if e != nil || net.ParseIP(host) == nil || net.ParseIP(host).IsUnspecified() {
		log.Fatal("укажите конкретный LAN IP:порт")
	}
	if !regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,31}$`).MatchString(*iface) {
		log.Fatal("invalid interface")
	}
	a := app{opt: *opt, iface: *iface, rciURL: "http://127.0.0.1:79/rci", client: &http.Client{Timeout: 8 * time.Second}, cache: map[string]observation{}}
	if *forward || *retry {
		var input io.Reader
		if *forward {
			input = os.Stdin
		}
		if err := a.forwardQueue(context.Background(), input); err != nil {
			if errors.Is(err, errQueued) {
				os.Exit(3)
			}
			log.Fatal(err)
		}
		return
	}
	if *event != "" {
		if err := a.handleSMS(context.Background(), *event); err != nil {
			log.Fatal("ошибка обработки SMS")
		}
		return
	}
	if err := os.MkdirAll(a.commandFile(""), 0700); err != nil {
		log.Fatal(err)
	}
	if err := a.setupDirectory(context.Background()); err != nil {
		log.Print("Доверенные номера: ", err)
	}
	if cfg, err := a.loadCommands(); err == nil && len(cfg.Commands) > 0 {
		if err = a.installCommandHook(); err != nil {
			log.Print("не удалось установить обработчик SMS")
		}
	}
	if err := a.resumeWatch(); err != nil {
		log.Print(err)
	}
	dir := filepath.Join(*opt, "etc/sms2gram-ui")
	path := filepath.Join(dir, "password.hash")
	hash, e := os.ReadFile(path)
	if e != nil && !os.IsNotExist(e) {
		log.Fatal(e)
	}
	if e == nil && len(hash) == 0 {
		log.Fatal("empty password hash")
	}
	sessions := auth.NewSessionStore(7 * 24 * time.Hour)
	au := auth.NewAuthenticator("", sessions)
	if scheme == "http" {
		au.CookieSuffix = "_http"
	}
	au.SetPasswordHash(string(hash), func(h string) error { return atomicFile(path, []byte(h), 0600) })
	go func() {
		for range time.Tick(time.Hour) {
			sessions.SweepExpired()
		}
	}()

	server := http.Server{Addr: addr, Handler: a.routes(au), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	if scheme == "http" {
		log.Fatal(server.ListenAndServe())
	}
	tls := auth.TLSPaths{CertPath: filepath.Join(dir, "tls/cert.pem"), KeyPath: filepath.Join(dir, "tls/key.pem")}
	if _, e := auth.EnsureTLS(tls, []string{host}); e != nil {
		log.Fatal(e)
	}
	log.Fatal(server.ListenAndServeTLS(tls.CertPath, tls.KeyPath))
}
