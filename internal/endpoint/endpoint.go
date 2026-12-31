// Package endpoint finds the Docker engines this machine can reach (F-30):
// DOCKER_HOST, the docker CLI contexts, the usual sockets, and engines inside
// WSL distros.
package endpoint

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// Endpoint is one way to reach an engine.
type Endpoint struct {
	// ID identifies the endpoint in the settings; it is stable across runs.
	ID string `json:"id"`
	// Name is what the user sees.
	Name string `json:"name"`
	// Address is a docker host (unix://, npipe://, tcp://, ssh://) or
	// wsl://<distro>. It is shown to the user.
	Address string `json:"address"`

	// Own: it is the VM of the app.
	Own bool `json:"-"`

	tlsDir     string // a context's certificates
	skipVerify bool
}

const defaultID = "default"

// Named returns the endpoint with its name in the current language, if the name
// is one of the app's and not a proper one.
func (e Endpoint) Named() Endpoint {
	switch {
	case e.Own:
		e.Name = i18n.T("このアプリの VM", "VM of this app")
	case e.ID == defaultID:
		e.Name = i18n.T("既定のエンジン", "Default engine")
	}
	return e
}

// Remote reports whether the engine runs on another machine, so that the
// folders its containers name cannot be checked here.
func (e Endpoint) Remote() bool {
	u, err := url.Parse(e.Address)
	if err != nil {
		return true
	}
	switch u.Scheme {
	case "unix", "npipe", "wsl":
		return false
	case "tcp", "http", "https":
		ip := net.ParseIP(u.Hostname())
		return u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback())
	}
	return true
}

// Distro returns the WSL distro the endpoint runs in, if it names one.
func (e Endpoint) Distro() string {
	d, _ := strings.CutPrefix(e.Address, "wsl://")
	if d == e.Address {
		return ""
	}
	return d
}

// Finder looks for endpoints. The zero value is not usable; use NewFinder.
type Finder struct {
	Home   string
	Getenv func(string) string
	GOOS   string
	// Distros lists the WSL distros that may run an engine. nil: none.
	Distros func(ctx context.Context) []string
}

func NewFinder() *Finder {
	home, _ := os.UserHomeDir()
	return &Finder{Home: home, Getenv: os.Getenv, GOOS: runtime.GOOS}
}

func (f *Finder) configDir() string {
	if dir := f.Getenv("DOCKER_CONFIG"); dir != "" {
		return dir
	}
	return filepath.Join(f.Home, ".docker")
}

// Find lists the endpoints, the one the docker CLI would use first. Endpoints
// with the same address are listed once.
func (f *Finder) Find(ctx context.Context) []Endpoint {
	var out []Endpoint
	seen := map[string]bool{}
	add := func(e Endpoint) {
		if key := strings.ToLower(e.Address); e.Address != "" && !seen[key] {
			seen[key] = true
			out = append(out, e)
		}
	}

	if host := f.Getenv("DOCKER_HOST"); host != "" {
		e := Endpoint{ID: "env", Name: "DOCKER_HOST", Address: host}
		if f.Getenv("DOCKER_TLS_VERIFY") != "" || f.Getenv("DOCKER_TLS") != "" {
			e.tlsDir = f.Getenv("DOCKER_CERT_PATH")
			if e.tlsDir == "" {
				e.tlsDir = f.configDir()
			}
			e.skipVerify = f.Getenv("DOCKER_TLS_VERIFY") == ""
		}
		add(e)
	}
	contexts := f.contexts()
	current := f.Getenv("DOCKER_CONTEXT")
	if current == "" {
		current = f.currentContext()
	}
	for _, c := range contexts {
		if c.ID == "context:"+current {
			add(c)
		}
	}
	for _, e := range f.sockets() {
		add(e)
	}
	for _, c := range contexts {
		add(c)
	}
	if f.Distros != nil {
		for _, d := range f.Distros(ctx) {
			add(Endpoint{ID: "wsl:" + d, Name: "WSL: " + d, Address: "wsl://" + d})
		}
	}
	return out
}

func (f *Finder) currentContext() string {
	data, err := os.ReadFile(filepath.Join(f.configDir(), "config.json"))
	if err != nil {
		return ""
	}
	var cfg struct{ CurrentContext string }
	_ = json.Unmarshal(data, &cfg)
	return cfg.CurrentContext
}

// contexts reads the docker CLI contexts from its files, so that the CLI does
// not have to be installed.
func (f *Finder) contexts() []Endpoint {
	root := filepath.Join(f.configDir(), "contexts")
	metas, _ := filepath.Glob(filepath.Join(root, "meta", "*", "meta.json"))
	var out []Endpoint
	for _, path := range metas {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var meta struct {
			Name      string
			Endpoints map[string]struct {
				Host          string
				SkipTLSVerify bool
			}
		}
		if json.Unmarshal(data, &meta) != nil || meta.Name == "" {
			continue
		}
		docker := meta.Endpoints["docker"]
		e := Endpoint{
			ID: "context:" + meta.Name, Name: meta.Name, Address: docker.Host, skipVerify: docker.SkipTLSVerify,
		}
		tlsDir := filepath.Join(root, "tls", filepath.Base(filepath.Dir(path)), "docker")
		if _, err := os.Stat(tlsDir); err == nil {
			e.tlsDir = tlsDir
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// sockets lists the well-known sockets that exist.
func (f *Finder) sockets() []Endpoint {
	if f.GOOS == "windows" {
		var out []Endpoint
		for _, p := range []struct{ id, name, pipe string }{
			{defaultID, "", "docker_engine"},
			{"desktop-linux", "Docker Desktop", "dockerDesktopLinuxEngine"},
		} {
			if _, err := os.Stat(`\\.\pipe\` + p.pipe); err == nil {
				out = append(out, Endpoint{ID: p.id, Name: p.name, Address: "npipe:////./pipe/" + p.pipe}.Named())
			}
		}
		return out
	}
	candidates := []struct{ id, name, path string }{
		{defaultID, "", "/var/run/docker.sock"},
		{"desktop", "Docker Desktop", filepath.Join(f.Home, ".docker/run/docker.sock")},
		{"colima", "Colima", filepath.Join(f.Home, ".colima/default/docker.sock")},
		{"rancher-desktop", "Rancher Desktop", filepath.Join(f.Home, ".rd/docker.sock")},
		{"orbstack", "OrbStack", filepath.Join(f.Home, ".orbstack/run/docker.sock")},
	}
	if dir := f.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		candidates = append(candidates, struct{ id, name, path string }{"rootless", "Rootless Docker", filepath.Join(dir, "docker.sock")})
	}
	var out []Endpoint
	real := map[string]bool{}
	for _, c := range candidates {
		target, err := filepath.EvalSymlinks(c.path)
		if err != nil {
			continue
		}
		// /var/run/docker.sock is often a link to one of the others.
		if real[target] {
			continue
		}
		real[target] = true
		out = append(out, Endpoint{ID: c.id, Name: c.name, Address: "unix://" + c.path}.Named())
	}
	return out
}

// Dial opens a connection to the engine.
func (e Endpoint) Dial(ctx context.Context) (net.Conn, error) {
	u, err := url.Parse(e.Address)
	if err != nil {
		return nil, fmt.Errorf(i18n.T("接続先 %q を読めません", "Cannot read the endpoint %q"), e.Address)
	}
	switch u.Scheme {
	case "unix":
		return (&net.Dialer{}).DialContext(ctx, "unix", u.Path)
	case "npipe":
		return dialPipe(ctx, strings.ReplaceAll(strings.TrimPrefix(e.Address, "npipe://"), "/", `\`))
	case "tcp", "http", "https":
		if e.tlsDir != "" || u.Scheme == "https" {
			cfg, err := e.tlsConfig(u.Hostname())
			if err != nil {
				return nil, err
			}
			return (&tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second}, Config: cfg}).DialContext(ctx, "tcp", u.Host)
		}
		return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", u.Host)
	case "ssh":
		args, err := sshArgs(u)
		if err != nil {
			return nil, err
		}
		return dialCommand("ssh", args...)
	case "wsl":
		return dialCommand("wsl.exe", "--distribution", e.Distro(), "--exec", "sh", "-c", wslDialScript)
	}
	return nil, fmt.Errorf(i18n.T("この形式の接続先には対応していません: %s", "Endpoints of this kind are not supported: %s"), e.Address)
}

// wslDialScript connects standard input and output to the engine in the
// distro. wsl --exec has no login shell, so add where docker usually is.
const wslDialScript = `PATH="$PATH:/usr/local/bin:/home/linuxbrew/.linuxbrew/bin:$HOME/.local/bin:$HOME/bin:/snap/bin"
exec docker --context default system dial-stdio`

func sshArgs(u *url.URL) ([]string, error) {
	host := u.Hostname()
	if host == "" || strings.HasPrefix(host, "-") || strings.HasPrefix(u.User.Username(), "-") {
		return nil, errors.New(i18n.T("ssh の接続先が正しくありません", "The ssh endpoint is not valid"))
	}
	// BatchMode: there is no terminal to ask for a password.
	args := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=10"}
	if user := u.User.Username(); user != "" {
		args = append(args, "-l", user)
	}
	if port := u.Port(); port != "" {
		args = append(args, "-p", port)
	}
	return append(args, "--", host, "docker", "system", "dial-stdio"), nil
}

func (e Endpoint) tlsConfig(host string) (*tls.Config, error) {
	cfg := &tls.Config{ServerName: host, InsecureSkipVerify: e.skipVerify, MinVersion: tls.VersionTLS12} // #nosec G402 -- the user's context says so
	if e.tlsDir == "" {
		return cfg, nil
	}
	if ca, err := os.ReadFile(filepath.Join(e.tlsDir, "ca.pem")); err == nil {
		cfg.RootCAs = x509.NewCertPool()
		if !cfg.RootCAs.AppendCertsFromPEM(ca) {
			return nil, errors.New(i18n.T("CA 証明書を読めません", "Cannot read the CA certificate"))
		}
	}
	cert, key := filepath.Join(e.tlsDir, "cert.pem"), filepath.Join(e.tlsDir, "key.pem")
	if _, err := os.Stat(cert); err == nil {
		pair, err := tls.LoadX509KeyPair(cert, key)
		if err != nil {
			return nil, fmt.Errorf(i18n.T("クライアント証明書を読めません: %w", "Cannot read the client certificate: %w"), err)
		}
		cfg.Certificates = []tls.Certificate{pair}
	}
	return cfg, nil
}
